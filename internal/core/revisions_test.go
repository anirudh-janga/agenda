package core

import (
	"strings"
	"testing"
)

// draft is a plan with the story titles in one wave.
func draft(title string, stories ...string) NewPlan {
	w := NewWave{Title: "One"}
	for _, s := range stories {
		w.Stories = append(w.Stories, story(s))
	}
	return NewPlan{Title: title, Goal: "Win", Waves: []NewWave{w}}
}

func titles(p *Plan) string {
	var list []string
	for _, w := range p.Waves {
		for _, st := range w.Stories {
			list = append(list, st.Title)
		}
	}
	return p.Title + ": " + strings.Join(list, " ")
}

func TestRevisionsSitSideBySide(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Plan", "a", "b")))
	if r := must[*Revision](t)(s.Revision(ctx, p.ID, 1)); r.Plan.Waves[0].Stories[1].Tasks[1].Details != "carefully" || r.Author != "planner" {
		t.Errorf("unexpected original: %+v", r)
	}
	one, two := draft("Plan", "a", "b", "c"), draft("Plan B", "d")
	must[*Plan](t)(s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "c was missing", Plan: &one}))
	must[*Plan](t)(s.ProposeRevision(ctx, "bob", p.ID, NewRevision{Summary: "start over", Plan: &two}))
	p = must[*Plan](t)(s.ProposeRevision(ctx, "eve", p.ID, NewRevision{Summary: "I doubt it"}))
	if got := titles(p); got != "Plan: a b" || !p.UnderReview() || len(p.Revisions) != 4 {
		t.Errorf("the draft is %q with %d revisions", got, len(p.Revisions))
	}
	if r := p.Revisions[3]; r.Number != 4 || r.Author != "eve" || r.Changes || r.Final {
		t.Errorf("unexpected critique: %+v", r)
	}
	if r := must[*Revision](t)(s.Revision(ctx, p.ID, 2)); r.Author != "ann" || len(r.Plan.Waves[0].Stories) != 3 {
		t.Errorf("unexpected revision: %+v", r)
	}
	_, err := s.Revision(ctx, p.ID, 5)
	wantErr(t, err, "the latest is 4")

	// The draft holds still.
	title := "x"
	_, err = s.EditStory(ctx, "ann", p.Waves[0].Stories[0].ID, StoryEdit{Title: &title})
	wantErr(t, err, "under review")
	_, err = s.CancelStory(ctx, "ann", p.Waves[0].Stories[0].ID, "no")
	wantErr(t, err, "under review")
	_, err = s.AddWaves(ctx, "ann", p.ID, one.Waves)
	wantErr(t, err, "under review")
	_, err = s.SetPlanStatus(ctx, User, p.ID, PlanActive)
	wantErr(t, err, "under review")
}

func TestFinalizing(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Plan", "a", "b")))
	if err := s.AddNote(ctx, "planner", 0, p.Waves[0].Stories[0].ID, "remember"); err != nil {
		t.Fatal(err)
	}
	one := draft("Plan", "a", "c")
	must[*Plan](t)(s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "c, not b", Plan: &one}))
	must[*Plan](t)(s.ProposeRevision(ctx, "bob", p.ID, NewRevision{Summary: "hm"}))
	merged := draft("Final plan", "a", "b", "c")
	for want, f := range map[string]FinalRevision{
		"either adopt_revision or plan":  {Latest: 3},
		"summary is required":            {Latest: 3, Plan: &merged},
		"latest revision of plan 1 is 3": {Latest: 2, Adopt: 2},
		"only a critique":                {Latest: 3, Adopt: 3},
		"no revision 9":                  {Latest: 3, Adopt: 9},
	} {
		_, err := s.FinalizePlan(ctx, "judge", p.ID, f)
		wantErr(t, err, want)
	}
	p = must[*Plan](t)(s.FinalizePlan(ctx, "judge", p.ID, FinalRevision{Latest: 3, Plan: &merged, Summary: "b and c"}))
	if got := titles(p); got != "Final plan: a b c" || p.UnderReview() || p.Final().Number != 4 || p.Status != PlanDraft {
		t.Errorf("got %q, final %+v, %s", got, p.Final(), p.Status)
	}
	if in := must[[]*Message](t)(s.Inbox(ctx, "ann", 0)); len(in) != 1 || in[0].Subject != "Plan 1 is final" {
		t.Errorf("ann got %+v", in)
	}
	found := false
	for _, a := range must[[]*Activity](t)(s.PlanActivity(ctx, p.ID, 50)) {
		found = found || a.Text == "remember"
	}
	if !found {
		t.Error("a note on the old draft is lost")
	}

	// Frozen: edits change the final version, and nothing else can.
	_, err := s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "late"})
	wantErr(t, err, "is final since revision 4")
	_, err = s.FinalizePlan(ctx, "ann", p.ID, FinalRevision{Latest: 4, Adopt: 1})
	wantErr(t, err, "is final since revision 4")
	title := "a2"
	if _, err := s.EditStory(ctx, "ann", p.Waves[0].Stories[0].ID, StoryEdit{Title: &title}); err != nil {
		t.Error(err)
	}
	p = must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanActive))
	if got := titles(p); got != "Final plan: a2 b c" {
		t.Errorf("got %q", got)
	}
	if r := must[*Revision](t)(s.Revision(ctx, p.ID, 1)); r.Plan.Title != "Plan" || len(r.Plan.Waves[0].Stories) != 2 {
		t.Errorf("the original changed: %+v", r.Plan)
	}
}

func TestAdoptingTheOriginalKeepsItsStories(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Plan", "a")))
	id := p.Waves[0].Stories[0].ID
	must[*Plan](t)(s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "fine as it is"}))
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanArchived))
	p = must[*Plan](t)(s.FinalizePlan(ctx, User, p.ID, FinalRevision{Latest: 2, Adopt: 1}))
	if p.Waves[0].Stories[0].ID != id || p.Final().Summary != "Adopted revision 1 as it is" {
		t.Errorf("story %d, final %+v", p.Waves[0].Stories[0].ID, p.Final())
	}
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanActive))
}

func TestOnlyDraftsAreRevised(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", twoWaves()))
	_, err := s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "x"})
	wantErr(t, err, "only a draft")
	_, err = s.FinalizePlan(ctx, "ann", p.ID, FinalRevision{Latest: 1, Adopt: 1})
	wantErr(t, err, "only a draft")
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanArchived))
	_, err = s.FinalizePlan(ctx, "ann", p.ID, FinalRevision{Latest: 1, Adopt: 1})
	wantErr(t, err, "only a draft")
	active := twoWaves()
	_, err = s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "x", Plan: &active})
	wantErr(t, err, "cannot activate")
}

func TestADraftBecomesARevision(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", draft("Plan", "a")))
	v2 := must[*Plan](t)(s.CreatePlan(ctx, "critic", draft("Plan (v2)", "a", "b")))
	_, err := s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "x", FromPlanID: p.ID})
	wantErr(t, err, "itself")
	p = must[*Plan](t)(s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "was plan 2", FromPlanID: v2.ID}))
	if r := must[*Revision](t)(s.Revision(ctx, p.ID, 2)); r.Author != "critic" || r.Plan.Title != "Plan (v2)" || len(r.Plan.Waves[0].Stories) != 2 {
		t.Errorf("unexpected revision: %+v", r)
	}
	if v2 = must[*Plan](t)(s.Plan(ctx, v2.ID)); v2.Status != PlanArchived {
		t.Errorf("the other draft is %s", v2.Status)
	}
	_, err = s.ProposeRevision(ctx, "ann", p.ID, NewRevision{Summary: "again", FromPlanID: v2.ID})
	wantErr(t, err, "has to be a draft")
}
