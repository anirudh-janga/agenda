package core

import (
	"strings"
	"testing"
)

func look(title string) NewHumanCheck {
	return NewHumanCheck{Title: title, Setup: []string{"start it"}, Steps: []string{"open it"}, Confirm: []string{"it glows"}, Teardown: []string{"stop it"}}
}

// checkedWave is an active plan with story a and a human check in wave 1, and
// story c in wave 2.
func checkedWave(t *testing.T) (*Store, *Plan) {
	n := twoWaves()
	n.Waves[0].Stories = n.Waves[0].Stories[:1]
	n.Waves[0].HumanChecks = []NewHumanCheck{look("glow")}
	s := newStore(t)
	return s, must[*Plan](t)(s.CreatePlan(t.Context(), "planner", n))
}

func TestTheNextWaveWaitsForThePerson(t *testing.T) {
	s, p := checkedWave(t)
	ctx := t.Context()
	check := p.Waves[0].HumanChecks[0]
	if check.Title != "glow" || check.Setup[0] != "start it" || check.Teardown[0] != "stop it" || check.Status != CheckPending {
		t.Errorf("unexpected check: %+v", check)
	}
	_, err := s.RecordHumanCheck(ctx, check.ID, true, "")
	wantErr(t, err, "cannot be checked yet")

	finish(t, s, "w", must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story)
	p = must[*Plan](t)(s.Plan(ctx, p.ID))
	if got := p.State(p.Waves[0]) + " " + p.State(p.Waves[1]); got != "validating locked" {
		t.Errorf("waves are %s", got)
	}
	_, err = s.ClaimNext(ctx, "w", 0)
	wantErr(t, err, "human checks")
	_, err = s.ClaimStory(ctx, "w", p.Waves[1].Stories[0].ID, false)
	wantErr(t, err, "later wave")
	if n := p.NeedsPerson(); n != 1 {
		t.Errorf("%d things need the person, want the check", n)
	}

	// A failure goes to those who did the work.
	_, err = s.RecordHumanCheck(ctx, check.ID, false, " ")
	wantErr(t, err, "say what was wrong")
	must[*Plan](t)(s.RecordHumanCheck(ctx, check.ID, false, "it is dark"))
	for _, name := range []string{"w", "planner"} {
		if in := must[[]*Message](t)(s.Inbox(ctx, name, 0)); len(in) != 1 || in[0].Sender != System || !strings.Contains(in[0].Body, "it is dark") {
			t.Errorf("%s got %+v", name, in)
		}
	}
	if n := must[*Plan](t)(s.Plan(ctx, p.ID)).NeedsPerson(); n != 0 {
		t.Errorf("%d things need the person while the agents fix it", n)
	}
	p = must[*Plan](t)(s.AddStories(ctx, "w", p.Waves[0].ID, []NewStory{story("fix")}))
	if got := p.State(p.Waves[0]); got != WaveOpen {
		t.Errorf("the wave is %s", got)
	}
	b := must[*Brief](t)(s.ClaimNext(ctx, "w", 0))
	if b.Story.Title != "fix" {
		t.Fatalf("claimed %s", b.Story.Title)
	}
	finish(t, s, "w", b.Story)
	p = must[*Plan](t)(s.Plan(ctx, p.ID))
	if c := p.Waves[0].HumanChecks[0]; c.Status != CheckPending {
		t.Errorf("the check is still %s", c.Status)
	}
	if n := p.NeedsPerson(); n != 1 {
		t.Errorf("%d things need the person, want the check again", n)
	}

	p = must[*Plan](t)(s.RecordHumanCheck(ctx, check.ID, true, "lovely"))
	if got := p.State(p.Waves[0]) + " " + p.State(p.Waves[1]); got != "finished open" {
		t.Errorf("waves are %s", got)
	}
	_, err = s.RecordHumanCheck(ctx, check.ID, false, "no")
	wantErr(t, err, "finished already")
	if b := must[*Brief](t)(s.ClaimNext(ctx, "w", 0)); b.Story.Title != "c" {
		t.Errorf("claimed %s", b.Story.Title)
	}
}

func TestThePersonFinishesThePlan(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := draft("Plan", "a")
	n.Activate = true
	n.Waves[0].HumanChecks = []NewHumanCheck{look("one"), look("two")}
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", n))
	finish(t, s, "w", must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story)
	checks := p.Waves[0].HumanChecks
	if p = must[*Plan](t)(s.RecordHumanCheck(ctx, checks[1].ID, true, "")); p.Status != PlanActive {
		t.Errorf("the plan is %s with a check left", p.Status)
	}
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanArchived))
	if p = must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanActive)); p.Status != PlanActive {
		t.Errorf("the plan is %s with a check left", p.Status)
	}
	if p = must[*Plan](t)(s.RecordHumanCheck(ctx, checks[0].ID, true, "")); p.Status != PlanDone {
		t.Errorf("the plan is %s", p.Status)
	}
	// One more check brings it back.
	if p = must[*Plan](t)(s.AddHumanChecks(ctx, "ann", p.Waves[0].ID, []NewHumanCheck{look("three")})); p.Status != PlanActive || p.State(p.Waves[0]) != WaveValidating {
		t.Errorf("the plan is %s, the wave %s", p.Status, p.State(p.Waves[0]))
	}
}

func TestEditingHumanChecks(t *testing.T) {
	s, p := checkedWave(t)
	ctx := t.Context()
	id := p.Waves[0].HumanChecks[0].ID
	p = must[*Plan](t)(s.EditHumanCheck(ctx, "w", id, HumanCheckEdit{Setup: []string{"npm start"}, Teardown: []string{}}))
	if c := p.Waves[0].HumanChecks[0]; c.Setup[0] != "npm start" || len(c.Teardown) != 0 || c.Steps[0] != "open it" {
		t.Errorf("unexpected check: %+v", c)
	}
	_, err := s.EditHumanCheck(ctx, "w", id, HumanCheckEdit{Confirm: []string{}})
	wantErr(t, err, "confirm needs")
	_, err = s.EditHumanCheck(ctx, "w", id, HumanCheckEdit{})
	wantErr(t, err, "nothing to change")
	finish(t, s, "w", must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story)
	must[*Plan](t)(s.RecordHumanCheck(ctx, id, true, ""))
	_, err = s.EditHumanCheck(ctx, "w", id, HumanCheckEdit{Setup: []string{"x"}})
	wantErr(t, err, "passed already")
}

func TestRevisionsCarryHumanChecks(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := draft("Plan", "a")
	n.Waves[0].HumanChecks = []NewHumanCheck{look("old")}
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", n))
	better := draft("Plan", "a", "b")
	better.Waves[0].HumanChecks = []NewHumanCheck{look("new")}
	must[*Plan](t)(s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "more", Plan: &better}))
	_, err := s.AddHumanChecks(ctx, "ann", p.Waves[0].ID, []NewHumanCheck{look("x")})
	wantErr(t, err, "under review")
	if r := must[*Revision](t)(s.Revision(ctx, p.ID, 1)); r.Plan.Waves[0].HumanChecks[0].Title != "old" {
		t.Errorf("unexpected original: %+v", r.Plan.Waves[0])
	}
	p = must[*Plan](t)(s.FinalizePlan(ctx, User, p.ID, FinalRevision{Latest: 2, Adopt: 2}))
	if c := p.Waves[0].HumanChecks; len(c) != 1 || c[0].Title != "new" || c[0].Status != CheckPending {
		t.Errorf("unexpected checks: %+v", c)
	}
}
