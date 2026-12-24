package core

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
)

func workers(st *Story) string {
	s := ""
	for _, c := range st.Contributors {
		s += c.String()
		if c.Completed {
			s += "*"
		}
		s += ";"
	}
	return s
}

func TestEveryoneWhoWorkedOnAStoryIsKept(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	b := must[*Brief](t)(s.ClaimNext(ctx, "ann", 0))
	id := b.Story.ID
	// Introducing itself late still counts for the story it holds.
	if err := s.Introduce(ctx, "ann", "claude", "opus"); err != nil {
		t.Fatal(err)
	}
	b = must[*Brief](t)(s.UpdateTasks(ctx, "ann", id, []TaskUpdate{{ID: b.Story.Tasks[0].ID, Status: TaskDone}}, nil))
	if task := b.Story.Tasks[0]; task.UpdatedBy != "ann" || task.UpdatedAt.IsZero() || b.Story.Tasks[1].UpdatedBy != "" {
		t.Errorf("unexpected tasks: %+v", task)
	}
	must[*Brief](t)(s.ReleaseStory(ctx, "ann", id, "out of time"))
	b = must[*Brief](t)(s.ClaimStory(ctx, "bob", id, false))
	b = finish(t, s, "bob", b.Story)
	if got := workers(b.Story); got != "ann (claude, opus);bob*;" {
		t.Errorf("worked on by %s", got)
	}

	// Later work under the same name does not rewrite the past.
	if err := s.Introduce(ctx, "ann", "claude", "sonnet"); err != nil {
		t.Fatal(err)
	}
	if got := workers(must[*Brief](t)(s.Brief(ctx, id)).Story); got != "ann (claude, opus);bob*;" {
		t.Errorf("after a new model: worked on by %s", got)
	}
	if err := s.Introduce(ctx, "ann", "claude", " "); err == nil {
		t.Error("accepted an empty model")
	}
}

func TestAnAgentThatNeverStartedDidNoWork(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()
	id := p.Waves[0].Stories[0].ID
	w, b, err := s.ReserveWindow(ctx, User, id, "claude", 4)
	if err != nil {
		t.Fatal(err)
	}
	if got := workers(b.Story); got != fmt.Sprintf("claude-%d (claude);", id) {
		t.Errorf("worked on by %s", got)
	}
	if err := s.WindowFailed(ctx, w, errors.New("no tmux")); err != nil {
		t.Fatal(err)
	}
	if got := workers(must[*Brief](t)(s.Brief(ctx, id)).Story); got != "" {
		t.Errorf("worked on by %s", got)
	}
}

func TestRevisionsNameTheModel(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Plan", "a")))
	if err := s.Introduce(ctx, "critic", "codex", "gpt"); err != nil {
		t.Fatal(err)
	}
	p = must[*Plan](t)(s.ProposeRevision(ctx, "critic", p.ID, NewRevision{Summary: "thin"}))
	if got := p.Revisions[len(p.Revisions)-1].By(); got != "critic (codex, gpt)" {
		t.Errorf("revision by %s", got)
	}
}

func TestLinksAndRepository(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()
	id := p.Waves[0].Stories[0].ID
	for address, want := range map[string]string{
		"":                                "complete address",
		"github.com/o/r":                  "complete address",
		"javascript:alert(1)":             "complete address",
		"file://host/etc/passwd":          "start with",
		"https://token@github.com/o/r":    "leave user names",
		"https://me:pass@example.com/doc": "leave user names",
	} {
		_, err := s.AddLink(ctx, "ann", NewLink{StoryID: id, URL: address})
		wantErr(t, err, want)
	}
	_, err := s.AddLink(ctx, "ann", NewLink{URL: "https://example.com"})
	wantErr(t, err, "either plan_id or story_id")
	_, err = s.AddLink(ctx, "ann", NewLink{StoryID: 999, URL: "https://example.com"})
	wantErr(t, err, "999")

	const pull = "https://github.com/o/r/pull/7"
	first := must[*Link](t)(s.AddLink(ctx, "ann", NewLink{StoryID: id, URL: pull}))
	again := must[*Link](t)(s.AddLink(ctx, "bob", NewLink{StoryID: id, URL: pull, Title: "The fix"}))
	if first.Kind != LinkPullRequest || again.ID != first.ID || again.AddedBy != "ann" {
		t.Errorf("unexpected links: %+v and %+v", first, again)
	}
	must[*Link](t)(s.AddLink(ctx, "ann", NewLink{PlanID: p.ID, URL: pull, Kind: LinkDocument}))
	p = must[*Plan](t)(s.Plan(ctx, p.ID))
	if l := p.Waves[0].Stories[0].Links; len(p.Links) != 1 || len(l) != 1 || l[0].Title != "The fix" {
		t.Errorf("unexpected links: %+v and %+v", p.Links, l)
	}
	if err := s.RemoveLink(ctx, "ann", first.ID); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s.RemoveLink(ctx, "ann", first.ID), "link")

	for _, address := range []string{"git@github.com:o/r.git", "ssh://git@github.com/o/r.git", "https://github.com/o/r"} {
		p = must[*Plan](t)(s.SetRepository(ctx, "ann", p.ID, Repository{URL: address, Branch: "main"}))
		if p.Repository.URL != address || p.Repository.Branch != "main" {
			t.Errorf("unexpected repository %+v", p.Repository)
		}
	}
	_, err = s.SetRepository(ctx, "ann", p.ID, Repository{Branch: "main"})
	wantErr(t, err, "needs a repository")
	_, err = s.SetRepository(ctx, "ann", p.ID, Repository{URL: "ssh://git:pass@github.com/o/r"})
	wantErr(t, err, "leave user names")
	if p = must[*Plan](t)(s.SetRepository(ctx, "ann", p.ID, Repository{})); p.Repository != (Repository{}) {
		t.Errorf("the repository is still %+v", p.Repository)
	}
}

func TestFinalizingKeepsLinksAndRepository(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Plan", "a")))
	must[*Plan](t)(s.SetRepository(ctx, "ann", p.ID, Repository{URL: "https://github.com/o/r"}))
	must[*Link](t)(s.AddLink(ctx, "ann", NewLink{StoryID: p.Waves[0].Stories[0].ID, URL: "https://example.com/design"}))
	better := draft("Plan", "a", "b")
	must[*Plan](t)(s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "more", Plan: &better}))
	p = must[*Plan](t)(s.FinalizePlan(ctx, User, p.ID, FinalRevision{Latest: 2, Adopt: 2}))
	if len(p.Links) != 1 || p.Repository.URL != "https://github.com/o/r" {
		t.Errorf("links %+v, repository %+v", p.Links, p.Repository)
	}
}

// A database from before attribution gets what its history still tells.
func TestAttributionOfPastWork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	db := must[*sql.DB](t)(sql.Open("sqlite", path))
	files := must[[]string](t)(fs.Glob(migrations, "migrations/*.sql"))
	for _, name := range files[:7] {
		if _, err := db.Exec(string(must[[]byte](t)(migrations.ReadFile(name)))); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, q := range []string{
		"PRAGMA user_version = 7",
		"INSERT INTO plans (id, title, goal, context, kind, status, created_by, created_at, updated_at) VALUES (1, 'P', 'g', '', 'software', 'active', 'planner', 1, 1)",
		"INSERT INTO waves (id, plan_id, position, title, goal) VALUES (1, 1, 1, 'W', '')",
		"INSERT INTO stories (id, wave_id, position, title, goal, details, status, assignee) VALUES (1, 1, 1, 'S', 'g', 'd', 'in_progress', 'claude-1')",
		"INSERT INTO tasks (id, story_id, position, title, details, status) VALUES (1, 1, 1, 'T', '', 'done'), (2, 1, 2, 'U', '', 'todo')",
		"INSERT INTO windows (plan_id, story_id, agent, program, opened_at) VALUES (1, 1, 'claude-1', 'claude', 5)",
		`INSERT INTO activity (plan_id, story_id, actor, kind, text, at) VALUES (1, 1, 'ann', 'story_claimed', 'x', 2),
			(1, 1, 'claude-1', 'story_claimed', 'x', 5), (1, 1, 'claude-1', 'task_done', 'T', 6)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st := must[*Brief](t)(open(t, path).Brief(t.Context(), 1)).Story
	if got := workers(st); got != "ann;claude-1 (claude);" {
		t.Errorf("worked on by %s", got)
	}
	if st.Tasks[0].UpdatedBy != "claude-1" || st.Tasks[0].UpdatedAt.UnixMilli() != 6 || st.Tasks[1].UpdatedBy != "" {
		t.Errorf("unexpected tasks: %+v, %+v", st.Tasks[0], st.Tasks[1])
	}
}
