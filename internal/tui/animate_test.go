package tui

import (
	"testing"

	"github.com/anirudh-janga/agenda/internal/core"
)

func TestOnlyWorkUnderWayMoves(t *testing.T) {
	h := start(t, 120, 30)
	h.Animate = true
	plan := h.create(newPlan("Alpha", "one", "two"))
	h.press("E")
	if h.animating {
		t.Fatal("animating although nothing is under way")
	}

	st := plan.Waves[0].Stories[0]
	one, two := storyName(st), storyName(plan.Waves[0].Stories[1])
	w, _, err := h.Store.ReserveWindow(t.Context(), core.User, st.ID, "claude", 9)
	if err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("⠋ "+one, "○ "+two)
	h.Update(frameMsg{})
	h.see("⠙ "+one, "○ "+two)
	h.wellFormed()
	if !h.animating {
		t.Error("the animation stopped while an agent works")
	}
	if h.animate() != nil {
		t.Error("a second animation started")
	}

	if err := h.Store.WindowClosed(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("● "+one, "agent gone")
	h.Update(frameMsg{})
	if h.animating {
		t.Error("still animating after the agent has gone")
	}
}

func TestClosedRowsMoveForWhatIsInThem(t *testing.T) {
	h := start(t, 120, 30)
	h.Animate = true
	one := storyName(h.create(newPlan("Alpha", "one")).Waves[0].Stories[0])
	if _, err := h.Store.ClaimNext(t.Context(), "bob", 0); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("▾ ● ALP Alpha", "▸ ⠋ 1. Wave")
	h.press("left") // close the plan
	h.see("▸ ⠋ ALP Alpha")
	h.press("E")
	h.see("▾ ● ALP Alpha", "▾ ● 1. Wave", "⠋ "+one)
}

func TestVerifyingMoves(t *testing.T) {
	h := start(t, 100, 30)
	st := &core.Story{Status: core.StoryVerifying}
	still := h.storyMark(st)
	h.Animate = true
	if h.storyMark(st) == still {
		t.Error("the mark of a story being verified does not move")
	}
}

func TestAnimationsCanBeOff(t *testing.T) {
	h := start(t, 100, 30)
	one := storyName(h.create(newPlan("Alpha", "one")).Waves[0].Stories[0])
	if _, err := h.Store.ClaimNext(t.Context(), "bob", 0); err != nil {
		t.Fatal(err)
	}
	h.press("E")
	h.refresh()
	h.see("● " + one)
	if h.animating {
		t.Error("animating although it is off")
	}
}
