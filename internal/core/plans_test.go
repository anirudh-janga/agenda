package core

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newStore(t *testing.T) *Store {
	return open(t, filepath.Join(t.TempDir(), "with ? odd % name", "agenda.db"))
}

func story(title string) NewStory {
	return NewStory{
		Title: title, Goal: "goal of " + title, Details: "how to do " + title,
		Acceptance: []string{"it works"}, PostSuccess: []string{"it works outside"},
		Tasks: []NewTask{{Title: "first"}, {Title: "second", Details: "carefully"}},
	}
}

// twoWaves is an active plan with stories a and b in wave 1, and c in wave 2.
func twoWaves() NewPlan {
	return NewPlan{Title: "Plan", Goal: "Win", Context: "shared", Activate: true, Waves: []NewWave{
		{Title: "One", Stories: []NewStory{story("a"), story("b")}},
		{Title: "Two", Stories: []NewStory{story("c")}},
	}}
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Fatalf("got error %v, want one containing %q", err, part)
	}
}

func TestPlanRoundTripAcrossHandles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	created := must[*Plan](t)(open(t, path).CreatePlan(t.Context(), "planner", twoWaves()))
	p := must[*Plan](t)(open(t, path).Plan(t.Context(), created.ID))

	if p.Kind != "software" || p.Context != "shared" || p.Status != PlanActive || p.CreatedBy != "planner" || p.CreatedAt.IsZero() {
		t.Errorf("unexpected plan: %+v", p)
	}
	if len(p.Waves) != 2 || len(p.Waves[0].Stories) != 2 || p.Waves[1].Stories[0].Title != "c" {
		t.Fatalf("unexpected tree: %+v", p.Waves)
	}
	st := p.Waves[0].Stories[1]
	if st.Title != "b" || len(st.Tasks) != 2 || st.Tasks[1].Title != "second" || st.Tasks[1].Details != "carefully" || st.Details != "how to do b" ||
		st.Acceptance[0].Text != "it works" || st.PostSuccess[0].Text != "it works outside" {
		t.Errorf("unexpected story: %+v", st)
	}
}

func TestInvalidPlansAreRejectedWhole(t *testing.T) {
	s := newStore(t)
	for want, breakIt := range map[string]func(*NewPlan){
		"title is required":                       func(p *NewPlan) { p.Title = "  " },
		"goal is required":                        func(p *NewPlan) { p.Goal = "" },
		"at least one wave":                       func(p *NewPlan) { p.Waves = nil },
		"at least one story":                      func(p *NewPlan) { p.Waves[1].Stories = nil },
		`wave 2 "Two": story 1 "c": goal`:         func(p *NewPlan) { p.Waves[1].Stories[0].Goal = "" },
		"details is required":                     func(p *NewPlan) { p.Waves[0].Stories[1].Details = " " },
		"acceptance_criteria needs at least one":  func(p *NewPlan) { p.Waves[1].Stories[0].Acceptance = nil },
		"post_success_checks needs at least one":  func(p *NewPlan) { p.Waves[1].Stories[0].PostSuccess = nil },
		"post_success_checks entry 1 is required": func(p *NewPlan) { p.Waves[1].Stories[0].PostSuccess = []string{""} },
	} {
		p := twoWaves()
		breakIt(&p)
		_, err := s.CreatePlan(t.Context(), "planner", p)
		wantErr(t, err, want)
	}
	if plans := must[[]*Plan](t)(s.Plans(t.Context())); len(plans) != 0 {
		t.Errorf("%d plans were left behind", len(plans))
	}
}

func TestFailedWriteLeavesNothing(t *testing.T) {
	s := newStore(t)
	if _, err := s.db.Exec(`CREATE TRIGGER boom BEFORE INSERT ON stories WHEN NEW.title = 'c'
		BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreatePlan(t.Context(), "planner", twoWaves())
	wantErr(t, err, "boom")
	var n int
	if err := s.db.QueryRow("SELECT (SELECT COUNT(*) FROM plans) + (SELECT COUNT(*) FROM checks)").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows left behind, err %v", n, err)
	}
}

func TestExtendPlan(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", twoWaves()))
	must[*Plan](t)(s.AddWaves(ctx, "planner", p.ID, []NewWave{{Title: "Three", Stories: []NewStory{story("d")}}}))
	p = must[*Plan](t)(s.AddStories(ctx, "planner", p.Waves[0].ID, []NewStory{story("e")}))
	if p.Waves[2].Title != "Three" || p.Waves[2].Position != 3 || p.Waves[0].Stories[2].Title != "e" {
		t.Errorf("unexpected tree: %+v", p.Waves)
	}
	must[*Plan](t)(s.SetPlanStatus(ctx, "planner", p.ID, PlanArchived))
	_, err := s.AddStories(ctx, "planner", p.Waves[0].ID, []NewStory{story("f")})
	wantErr(t, err, "archived")
	_, err = s.AddStories(ctx, "planner", 99, []NewStory{story("f")})
	wantErr(t, err, "no wave 99")
}

func TestPlanStatusChanges(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	n.Activate = false
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", n))
	if p.Status != PlanDraft {
		t.Fatalf("status %q, want draft", p.Status)
	}
	_, err := s.SetPlanStatus(ctx, User, p.ID, PlanPaused)
	wantErr(t, err, "is draft and cannot become paused")
	_, err = s.SetPlanStatus(ctx, User, p.ID, PlanDone)
	wantErr(t, err, "becomes done when its stories are")
	for _, status := range []string{PlanActive, PlanPaused, PlanActive, PlanArchived, PlanActive} {
		if p = must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, status)); p.Status != status {
			t.Fatalf("status %q, want %q", p.Status, status)
		}
	}
	if a := must[[]*Activity](t)(s.PlanActivity(ctx, p.ID, 1)); a[0].Kind != "plan_active" || a[0].Actor != User {
		t.Errorf("unexpected activity: %+v", a[0])
	}
}

func TestConcurrentOpenMigratesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s, err := Open(context.Background(), path)
			if err != nil {
				t.Error(err)
				return
			}
			s.Close()
		})
	}
	wg.Wait()
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	if _, err := open(t, path).db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	_, err := Open(t.Context(), path)
	wantErr(t, err, "upgrade agenda")
}
