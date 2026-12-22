package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anirudh-janga/agenda/internal/core"
)

// harness drives the app the way the runtime would, minus the terminal.
type harness struct {
	t *testing.T
	*app
}

func start(t *testing.T, width, height int) harness {
	t.Helper()
	store, err := core.Open(t.Context(), filepath.Join(t.TempDir(), "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h := harness{t, newApp(t.Context(), Options{Store: store, Refresh: time.Second, Addr: "127.0.0.1:1"})}
	h.Update(tea.WindowSizeMsg{Width: width, Height: height})
	h.refresh()
	return h
}

func (h harness) refresh() { h.t.Helper(); h.Update(h.load()()) }

func (h harness) press(keys ...string) {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k, Code: []rune(k)[0]}
		switch k {
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		}
		h.Update(msg)
	}
	h.refresh()
}

func (h harness) screen() string { return ansi.Strip(h.render()) }

func (h harness) see(parts ...string) {
	h.t.Helper()
	for _, part := range parts {
		if !strings.Contains(h.screen(), part) {
			h.t.Errorf("%q is not on the screen:\n%s", part, h.screen())
		}
	}
}

func (h harness) wellFormed() {
	h.t.Helper()
	lines := strings.Split(h.render(), "\n")
	if len(lines) != h.height {
		h.t.Errorf("%dx%d: drew %d lines", h.width, h.height, len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != h.width {
			h.t.Errorf("%dx%d: line %d is %d wide: %q", h.width, h.height, i, w, ansi.Strip(l))
			return
		}
	}
}

func newPlan(title string, stories ...string) core.NewPlan {
	w := core.NewWave{Title: "Wave of " + title}
	for _, s := range stories {
		w.Stories = append(w.Stories, core.NewStory{Title: s, Goal: "goal", Details: "details of " + s,
			Acceptance: []string{"criterion"}, PostSuccess: []string{"real test"}, Tasks: []core.NewTask{{Title: "task of " + s}}})
	}
	return core.NewPlan{Title: title, Goal: "goal", Activate: true, Waves: []core.NewWave{w}}
}

func (h harness) create(n core.NewPlan) *core.Plan {
	h.t.Helper()
	p, err := h.Store.CreatePlan(h.t.Context(), "planner", n)
	if err != nil {
		h.t.Fatal(err)
	}
	h.refresh()
	return p
}

func TestTreeOpensDownToATask(t *testing.T) {
	h := start(t, 100, 30)
	h.see("No plans yet", "server off")
	h.create(newPlan("Alpha", "story one"))
	h.see("Alpha", "1. Wave of Alpha")
	h.press("j", "right", "j")
	h.see("story one", "details of story one", "Acceptance criteria", "Post-success checks")
	h.press("enter", "j")
	h.see("task of story one", "Part of")
	h.press("left") // to the story
	h.press("left") // close it
	if strings.Contains(h.screen(), "▾ ○ story one") {
		t.Error("the story is still open")
	}
}

func TestRefreshKeepsSelectionAndOpenRows(t *testing.T) {
	h := start(t, 100, 30)
	h.create(newPlan("Alpha", "one", "two"))
	h.press("j", "right", "j", "j")
	selected := h.lists[0].selected()
	h.create(newPlan("Beta", "three")) // newer plans go on top
	if got := h.lists[0].selected(); got != selected {
		t.Errorf("selection moved from %s to %s", selected, got)
	}
	h.see("Beta", "details of two")

	// A change made elsewhere appears on the next refresh.
	if _, err := h.Store.ClaimNext(t.Context(), "far-away", 1); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("far-away")
	h.press("k")
	h.see("Activity", "Claimed the story")
}

func TestLayoutIsExactAtAnySize(t *testing.T) {
	h := start(t, 80, 24)
	n := newPlan("A title that is much too long to fit in any reasonable column 日本語の計画", "one", "two")
	n.Goal = strings.Repeat("長い goal ", 40)
	h.create(n)
	h.press("E", "j", "j")
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}, {70, 20}, {69, 20}, {45, 10}, {30, 8}} {
		h.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for range 3 { // list, details, help
			h.wellFormed()
			h.press("tab")
		}
		h.press("?")
		h.wellFormed()
		h.press("x")
	}
	for _, size := range [][2]int{{0, 0}, {1, 1}, {10, 3}} { // must not panic
		h.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		h.press("j", "tab", "G")
		h.render()
	}
}

func TestScrollStaysInRange(t *testing.T) {
	h := start(t, 80, 12)
	var stories []string
	for i := range 30 {
		stories = append(stories, fmt.Sprintf("story %02d", i))
	}
	h.create(newPlan("Alpha", stories...))
	h.press("E", "G")
	h.see("task of story 29")
	h.press("k", "tab", "G", "G")
	h.see("details of story 29", "100%")
	h.press("g", "tab", "g")
	h.see("Alpha", "Goal")
	h.press("G", "C")
	h.see("Alpha")
	h.wellFormed()
}

func TestTextFromAgentsCannotBreakTheScreen(t *testing.T) {
	h := start(t, 80, 24)
	n := newPlan("evil\x1b[2J\x1b[31m\ntitle", "one")
	n.Goal = "a\tb\r\x07\x1b]0;owned\x07 c\u009b2J"
	h.create(n)
	h.see("evil title", "a    b c2J")
	if strings.ContainsAny(h.screen(), "\x1b\x07\r\t\u009b") {
		t.Error("control characters reached the screen")
	}
	h.wellFormed()
}

func TestFilterHidesArchivedPlans(t *testing.T) {
	h := start(t, 100, 30)
	p := h.create(newPlan("Alpha", "one"))
	if _, err := h.Store.SetPlanStatus(t.Context(), core.User, p.ID, core.PlanArchived); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("No open plans")
	h.press("f", "f")
	h.see("Alpha", "filter: archived")
}
