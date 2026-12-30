package core

import (
	"testing"
)

func TestEditWave(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()

	_, err := s.EditWave(ctx, "ann", p.Waves[0].ID, WaveEdit{})
	wantErr(t, err, "nothing to change")
	blank := "   "
	_, err = s.EditWave(ctx, "ann", p.Waves[0].ID, WaveEdit{Title: &blank})
	wantErr(t, err, "title is required")

	title, goal := "Merged wave", "Everything together"
	p = must[*Plan](t)(s.EditWave(ctx, "ann", p.Waves[0].ID, WaveEdit{Title: &title, Goal: &goal}))
	if p.Waves[0].Title != "Merged wave" || p.Waves[0].Goal != "Everything together" {
		t.Errorf("unexpected wave %+v", p.Waves[0])
	}

	// Clearing goal is allowed.
	empty := ""
	p = must[*Plan](t)(s.EditWave(ctx, "ann", p.Waves[0].ID, WaveEdit{Goal: &empty}))
	if p.Waves[0].Goal != "" {
		t.Errorf("goal was not cleared: %q", p.Waves[0].Goal)
	}

	// Refused on archived plans.
	must[*Plan](t)(s.SetPlanStatus(ctx, "ann", p.ID, PlanArchived))
	_, err = s.EditWave(ctx, "ann", p.Waves[0].ID, WaveEdit{Title: &title})
	wantErr(t, err, "archived")
}

func TestMoveStories(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()
	w1, w2 := p.Waves[0], p.Waves[1]
	storyC := w2.Stories[0]
	origCode := storyC.Code

	// Move story c from wave 2 into wave 1 (which is open).
	p = must[*Plan](t)(s.MoveStories(ctx, "ann", []int64{storyC.ID, storyC.ID}, w1.ID))
	if len(p.Waves[0].Stories) != 3 || len(p.Waves[1].Stories) != 0 {
		t.Fatalf("unexpected story counts: %d, %d", len(p.Waves[0].Stories), len(p.Waves[1].Stories))
	}
	if p.Waves[0].Stories[2].ID != storyC.ID || p.Waves[0].Stories[2].Code != origCode {
		t.Errorf("story code changed or wrong order: %+v", p.Waves[0].Stories[2])
	}

	// Refused across plans.
	other := must[*Plan](t)(s.CreatePlan(ctx, "ann", twoWaves()))
	_, err := s.MoveStories(ctx, "ann", []int64{storyC.ID}, other.Waves[0].ID)
	wantErr(t, err, "belongs to plan")

	// Empty list refused.
	_, err = s.MoveStories(ctx, "ann", nil, w1.ID)
	wantErr(t, err, "at least one story_id")
}

func TestDeleteAndMergeWaves(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	n.Waves = append(n.Waves, NewWave{Title: "Three", Stories: []NewStory{story("d")}})
	n.Waves[1].HumanChecks = []NewHumanCheck{{Title: "Check 2", Steps: []string{"look"}, Confirm: []string{"ok"}}}
	p := must[*Plan](t)(s.CreatePlan(ctx, "ann", n))
	w1, w2, w3 := p.Waves[0], p.Waves[1], p.Waves[2]

	// Deleting a non-empty wave without move_to_wave_id is refused.
	_, err := s.DeleteWave(ctx, "ann", w2.ID, 0)
	wantErr(t, err, "not empty")

	// Cannot merge into self.
	_, err = s.DeleteWave(ctx, "ann", w2.ID, w2.ID)
	wantErr(t, err, "cannot be the wave being deleted")

	// Merge wave 2 (story c + Check 2) into wave 1 and delete wave 2.
	p = must[*Plan](t)(s.DeleteWave(ctx, "ann", w2.ID, w1.ID))
	if len(p.Waves) != 2 {
		t.Fatalf("expected 2 waves, got %d", len(p.Waves))
	}
	if p.Waves[0].Position != 1 || p.Waves[1].Position != 2 || p.Waves[1].ID != w3.ID {
		t.Errorf("waves not renumbered: %+v", p.Waves)
	}
	if len(p.Waves[0].Stories) != 3 || len(p.Waves[0].HumanChecks) != 1 || p.Waves[0].HumanChecks[0].Title != "Check 2" {
		t.Errorf("stories or checks not merged: %d stories, %d checks", len(p.Waves[0].Stories), len(p.Waves[0].HumanChecks))
	}

	// Move story d out of wave 3, then delete the now-empty wave 3.
	p = must[*Plan](t)(s.MoveStories(ctx, "ann", []int64{p.Waves[1].Stories[0].ID}, w1.ID))
	p = must[*Plan](t)(s.DeleteWave(ctx, "ann", w3.ID, 0))
	if len(p.Waves) != 1 || len(p.Waves[0].Stories) != 4 {
		t.Fatalf("expected 1 wave with 4 stories, got %d waves / %d stories", len(p.Waves), len(p.Waves[0].Stories))
	}

	// Cannot delete the last wave of a plan.
	_, err = s.DeleteWave(ctx, "ann", w1.ID, 0)
	wantErr(t, err, "only wave")
}

func TestMoveStoriesTriggersHumanCheckValidation(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	n.Waves[0].HumanChecks = []NewHumanCheck{{Title: "Look", Steps: []string{"open"}, Confirm: []string{"works"}}}
	p := must[*Plan](t)(s.CreatePlan(ctx, "ann", n))
	w1, w2 := p.Waves[0], p.Waves[1]

	// Move both open stories out of wave 1 into wave 2; wave 1 now waits for human check.
	p = must[*Plan](t)(s.MoveStories(ctx, "ann", []int64{w1.Stories[0].ID, w1.Stories[1].ID}, w2.ID))
	if got := p.State(p.Waves[0]); got != WaveValidating {
		t.Errorf("wave 1 state = %s, want validating", got)
	}
	if p.NeedsPerson() != 1 {
		t.Errorf("NeedsPerson = %d, want 1", p.NeedsPerson())
	}
}

func TestWaveChangesRefusedUnderReview(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	n.Activate = false
	p := must[*Plan](t)(s.CreatePlan(ctx, "ann", n))
	must[*Plan](t)(s.ProposeRevision(ctx, "bob", p.ID, NewRevision{Summary: "looks okay"}))

	title := "New"
	_, err := s.EditWave(ctx, "ann", p.Waves[0].ID, WaveEdit{Title: &title})
	wantErr(t, err, "under review")
	_, err = s.MoveStories(ctx, "ann", []int64{p.Waves[1].Stories[0].ID}, p.Waves[0].ID)
	wantErr(t, err, "under review")
	_, err = s.DeleteWave(ctx, "ann", p.Waves[1].ID, p.Waves[0].ID)
	wantErr(t, err, "under review")
}
