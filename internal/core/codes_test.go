package core

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
)

func storyCodes(p *Plan) (codes []string) {
	for _, w := range p.Waves {
		for _, st := range w.Stories {
			codes = append(codes, st.Code)
		}
	}
	return codes
}

func TestStoriesShareTheCodeOfTheirPlan(t *testing.T) {
	s, p := activePlan(t)
	ctx, c := t.Context(), p.Code
	if want := fmt.Sprintf("[%s-1 %s-2 %s-3]", c, c, c); fmt.Sprint(storyCodes(p)) != want {
		t.Errorf("got %v, want %s", storyCodes(p), want)
	}
	// A story added to the first wave does not change the codes of the others.
	p = must[*Plan](t)(s.AddStories(ctx, "planner", p.Waves[0].ID, []NewStory{story("d")}))
	if want := fmt.Sprintf("[%s-1 %s-2 %s-4 %s-3]", c, c, c, c); fmt.Sprint(storyCodes(p)) != want {
		t.Errorf("got %v, want %s", storyCodes(p), want)
	}
	last := p.Waves[1].Stories[0]
	if b := must[*Brief](t)(s.Brief(ctx, last.ID)); b.Story.Code != last.Code {
		t.Errorf("the brief says %s, the plan %s", b.Story.Code, last.Code)
	}
}

func TestCodesComeFromTheTitle(t *testing.T) {
	taken := map[string]bool{}
	for _, c := range []struct{ title, want string }{
		{"Move to Postgres", "MTP"},
		{"Move to Postgres", "MOT"}, // the next one, because the first is taken
		{"Alpha", "ALP"},
		{"alpha", "ALH"},
		{"Stats page", "STP"},
		{"Don't panic", "DOP"},
		{"Agenda stats system", "AGS"}, // not the initials
		{"Über-Größe", "BEG"},
		{"Go", "GOA"},
		{"Go", "GOB"},
		{"計画 2027", "AAA"},
		{"", "AAB"},
	} {
		got := makeCode(c.title, taken)
		if got != c.want {
			t.Errorf("%q has the code %s, want %s", c.title, got, c.want)
		}
		taken[got] = true
	}

	// The last one that is free is found, and then there is none.
	for i := range 26 * 26 * 26 {
		taken[string([]byte{byte('A' + i/26/26), byte('A' + i/26%26), byte('A' + i%26)})] = true
	}
	delete(taken, "ABC")
	if code := makeCode("Alpha", taken); code != "ABC" {
		t.Errorf("got %q, want the only free code", code)
	}
	taken["ABC"] = true
	if code := makeCode("Alpha", taken); code != "" {
		t.Errorf("got %q although every code is taken", code)
	}
}

func TestPlansKeepTheirCode(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	one := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Move to Postgres", "a")))
	two := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Move to Postgres", "a")))
	if one.Code != "MTP" || two.Code == "MTP" || two.Code == "" {
		t.Errorf("the plans have the codes %q and %q", one.Code, two.Code)
	}
	better := draft("Leave Oracle now", "a", "b")
	must[*Plan](t)(s.ProposeRevision(ctx, "ann", one.ID, NewRevision{Summary: "more", Plan: &better}))
	p := must[*Plan](t)(s.FinalizePlan(ctx, User, one.ID, FinalRevision{Latest: 2, Adopt: 2}))
	if p.Code != "MTP" || fmt.Sprint(storyCodes(p)) != "[MTP-1 MTP-2]" {
		t.Errorf("with a new title the plan has the code %s, and its stories %v", p.Code, storyCodes(p))
	}
}

// Plans from before codes get one too.
func TestCodesOfPastPlans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	db := must[*sql.DB](t)(sql.Open("sqlite", path))
	files := must[[]string](t)(fs.Glob(migrations, "migrations/*.sql"))
	run := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, name := range files[:10] {
		run(string(must[[]byte](t)(migrations.ReadFile(name))))
	}
	run("PRAGMA user_version = 10")
	for plan := 1; plan <= 3; plan++ {
		run(fmt.Sprintf("INSERT INTO plans (id, title, goal, context, kind, status, created_by, created_at, updated_at) VALUES (%d, 'P', 'g', '', 'software', 'archived', 'planner', 1, 1)", plan))
		run(fmt.Sprintf("INSERT INTO waves (id, plan_id, position, title, goal) VALUES (%d, %d, 1, 'W', '')", plan, plan))
		run(fmt.Sprintf("INSERT INTO stories (wave_id, position, title, goal, details) VALUES (%d, 1, 'S', 'g', 'd')", plan))
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range must[[]*Plan](t)(open(t, path).Plans(t.Context(), PlanArchived)) {
		if len(p.Code) != 3 || seen[p.Code] || fmt.Sprint(storyCodes(p)) != "["+p.Code+"-1]" {
			t.Errorf("plan %d has the code %q, and its stories %v", p.ID, p.Code, storyCodes(p))
		}
		seen[p.Code] = true
	}
	if len(seen) != 3 {
		t.Errorf("found the codes %v", seen)
	}
}
