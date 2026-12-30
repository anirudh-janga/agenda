package core

import (
	"testing"
	"time"
)

func seen(t *testing.T, s *Store, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := s.Seen(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThePlanShowsWhatNeedsThePerson(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	n.Activate = false
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", n))
	needs := func(when string, want int) {
		t.Helper()
		if got := must[*Plan](t)(s.Plan(ctx, p.ID)).NeedsPerson(); got != want {
			t.Errorf("%s, %d things need the person, want %d", when, got, want)
		}
	}
	needs("as a draft", 1)
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanActive))
	needs("when active", 0)

	st := p.Waves[0].Stories[0]
	w, _, err := s.ReserveWindow(ctx, User, st.ID, "claude", 9)
	if err != nil {
		t.Fatal(err)
	}
	needs("with an agent at work", 0)
	if err := s.WindowClosed(ctx, w); err != nil {
		t.Fatal(err)
	}
	needs("with the agent gone", 1)
	s.now = func() time.Time { return time.Now().Add(time.Minute) }
	seen(t, s, w.Agent) // it went on somewhere else
	needs("with the agent back", 0)
	must[*Brief](t)(s.BlockStory(ctx, w.Agent, st.ID, "need a key"))
	needs("when blocked", 1)
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanPaused))
	needs("when paused", 0)
}

func TestAgentNames(t *testing.T) {
	s := newStore(t)
	for _, name := range []string{"", "Ann", "a b", User, System} {
		if s.Seen(t.Context(), name) == nil {
			t.Errorf("%q was accepted", name)
		}
	}
	seen(t, s, "claude-1.a_b")
}

func TestAgentsShowTheirWork(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	seen(t, s, "w")
	must[*Brief](t)(s.ClaimNext(ctx, "w", 0))
	a := must[[]*Agent](t)(s.Agents(ctx))
	if len(a) != 1 || a[0].Stories[0] != "1 a (in_progress)" {
		t.Errorf("unexpected agents %+v", a[0])
	}
}
