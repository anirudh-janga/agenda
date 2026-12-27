package tui

import (
	"fmt"
	"image/color"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/launch"
	"github.com/anirudh-janga/agenda/internal/logfile"
)

// harness drives the app the way the runtime would, minus the terminal.
type harness struct {
	t *testing.T
	*app
}

// start opens the UI with zen mode off, so that every plan is in view.
func start(t *testing.T, width, height int) harness {
	t.Helper()
	h := startZen(t, width, height)
	h.screens[0].(*plans).all = true
	return h
}

// startZen opens the UI the way a person finds it.
func startZen(t *testing.T, width, height int) harness {
	t.Helper()
	store, err := core.Open(t.Context(), filepath.Join(t.TempDir(), "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h := harness{t, newApp(t.Context(), Options{Store: store, Refresh: time.Second, Addr: "127.0.0.1:1",
		LogPath: filepath.Join(t.TempDir(), "agenda.log")})}
	h.Update(tea.WindowSizeMsg{Width: width, Height: height})
	h.refresh()
	return h
}

func (h harness) refresh() { h.t.Helper(); h.Update(h.load()()) }

// run sends a message, and the result of any action it starts.
func (h harness) run(msg tea.Msg) {
	_, cmd := h.Update(msg)
	if cmd == nil || h.form != nil && !h.form.sending {
		return // an open form only starts its cursor blinking
	}
	if done, ok := cmd().(doneMsg); ok {
		h.Update(done)
	}
}

func (h harness) press(keys ...string) {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k, Code: []rune(k)[0]}
		switch k {
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "ctrl+s":
			msg = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		}
		h.run(msg)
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

func (h harness) hide(parts ...string) {
	h.t.Helper()
	for _, part := range parts {
		if strings.Contains(h.screen(), part) {
			h.t.Errorf("%q should not be on the screen:\n%s", part, h.screen())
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
	st := h.create(newPlan("Alpha", "story one")).Waves[0].Stories[0]
	h.see("Alpha", "0 of 1 story", "1. Wave of Alpha", "open · 0 of 1 story")
	h.press("j", "right", "j")
	h.see("● ALP Alpha", "▸ ○ ALP-1 story one")
	h.hide("details of story one")
	h.press("d")
	h.see("details of story one", "Acceptance criteria", "Post-success checks", "esc close", fmt.Sprintf("%s · story %d", st.Code, st.ID))
	h.press("enter", "j", "esc") // the list is out of reach behind the dialog
	h.hide("details of story one", "task of story one")
	h.press("enter", "j", "d")
	h.see("task of story one", "Part of", st.Code+" story one")
	h.press("d")
	h.hide("Part of")
	h.press("left") // to the story
	h.press("left") // close it
	if strings.Contains(h.screen(), "▾ ○ "+storyName(st)) {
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
	h.see("Beta")
	h.press("d")
	h.see("details of two")
	h.press("d")

	// A change made elsewhere appears on the next refresh.
	if _, err := h.Store.ClaimNext(t.Context(), "far-away", 1); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("in progress · far-away · 0 of 1 task")
	h.press("k", "d")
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
		h.wellFormed()
		h.press("d")
		h.wellFormed()
		h.press("G")
		h.wellFormed()
		h.press("d")
		h.press("?")
		h.wellFormed()
		h.press("x")
	}
	for _, size := range [][2]int{{0, 0}, {1, 1}, {10, 3}} { // must not panic
		h.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		h.press("j", "d", "G")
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
	h.see("task of story 29 · to do")
	for range 70 { // the selected row stays in view, whatever the rows' heights
		h.press("k")
		l := h.lists[0]
		if !strings.Contains(h.screen(), "▎") || !strings.Contains(h.screen(), ansi.Strip(l.rows[l.cursor].title)) {
			t.Fatalf("row %d is out of view:\n%s", l.cursor, h.screen())
		}
		if r := l.rows[l.cursor]; strings.Count(h.screen(), "▎") != r.height() {
			t.Fatalf("row %d is cut off:\n%s", l.cursor, h.screen())
		}
	}
	h.press("G")
	h.press("k", "d", "G", "G")
	h.see("details of story 29", "100%")
	h.press("g", "esc", "g", "j", "d")
	h.see("Alpha", "Goal")
	h.press("d")
	h.press("G", "C")
	h.see("Alpha")
	h.wellFormed()
}

func TestTextFromAgentsCannotBreakTheScreen(t *testing.T) {
	h := start(t, 80, 24)
	n := newPlan("evil\x1b[2J\x1b[31m\ntitle", "one")
	n.Goal = "a\tb\r\x07\x1b]0;owned\x07 c\u009b2J"
	h.create(n)
	h.see("evil title")
	h.press("d")
	h.see("a    b c2J")
	if strings.ContainsAny(h.screen(), "\x1b\x07\r\t\u009b") {
		t.Error("control characters reached the screen")
	}
	h.wellFormed()
}

func TestPlansAreGroupedByStatus(t *testing.T) {
	h := start(t, 100, 40)
	ctx := t.Context()
	set := func(p *core.Plan, status string) {
		t.Helper()
		if _, err := h.Store.SetPlanStatus(ctx, "bob", p.ID, status); err != nil {
			t.Fatal(err)
		}
		h.refresh()
	}
	open := h.create(newPlan("Opened", "one"))
	h.see("▾ · Open · 1 plan", "Plans 2/") // on the plan, so that s works at once
	h.hide("Drafts", "Paused", "Closed")
	n := newPlan("Drafted", "two")
	n.Activate = false
	h.create(n)
	set(h.create(newPlan("Resting", "three")), core.PlanPaused)
	set(h.create(newPlan("Shelved", "four")), core.PlanArchived)
	if _, err := h.Store.CancelStory(ctx, "bob", h.create(newPlan("Finished", "five")).Waves[0].Stories[0].ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("▾ · Drafts · 1 plan", "Drafted", "▾ · Open · 1 plan", "Opened", "▸ · Paused · 1 plan", "▸ · Closed · 2 plans")
	h.hide("Resting", "Shelved", "Finished")
	last := -1
	for _, name := range []string{"Drafts", "Open ·", "Paused", "Closed"} {
		at := strings.Index(h.screen(), name)
		if at < last {
			t.Errorf("%s is out of order", name)
		}
		last = at
	}
	h.wellFormed()

	h.press("G", "d")
	h.see("done or archived", "Shelved", "Finished")
	h.wellFormed()
	h.press("d", "s")
	h.see("Select a plan")
	h.press("right")
	h.see("Shelved", "archived", "Finished", "done")
	h.press("left")
	h.hide("Shelved")

	h.press("E") // everything with work left
	h.see("Resting", "task of three")
	h.hide("Shelved")
	h.press("C")
	h.see("Resting", "Opened")
	h.hide("task of")

	// A plan moves as its status changes.
	h.press("g", "j", "j", "j")
	if got, want := h.lists[0].selected(), makeKey(planKey, open.ID); got != want {
		t.Fatalf("selected %s, not %s", got, want)
	}
	set(open, core.PlanArchived)
	h.see("Closed · 3 plans")
	h.hide("Open ·", "Opened")
	h.wellFormed()
}

func TestZenModeShowsOnlyActivePlans(t *testing.T) {
	h := startZen(t, 100, 40)
	h.see("No plans yet", "z zen: on")
	h.hide("hidden")
	active := h.create(newPlan("Opened", "one"))
	n := newPlan("Drafted", "two")
	n.Activate = false
	h.create(n)
	set := func(p *core.Plan, status string) {
		t.Helper()
		if _, err := h.Store.SetPlanStatus(t.Context(), "bob", p.ID, status); err != nil {
			t.Fatal(err)
		}
		h.refresh()
	}
	set(h.create(newPlan("Resting", "three")), core.PlanPaused)
	set(h.create(newPlan("Shelved", "four")), core.PlanArchived)
	h.see("z zen: on (1 draft hidden)", "Opened", "Plans 1/2") // the plan and its wave
	h.hide("Open ·", "Drafted", "Resting", "Shelved")
	h.wellFormed()

	// Only what is in view opens.
	h.press("E")
	h.see("task of one")
	h.press("z")
	h.see("z zen: off", "Drafts · 1 plan", "Open · 1 plan", "Paused · 1 plan", "Closed · 1 plan", "task of one")
	h.hide("task of two", "hidden")
	key := makeKey(planKey, active.ID)
	if got := h.lists[0].selected(); got != key {
		t.Errorf("turning zen off moved the selection from %s to %s", key, got)
	}
	h.press("z")
	if got := h.lists[0].selected(); got != key {
		t.Errorf("turning zen on moved the selection from %s to %s", key, got)
	}

	// A selection that zen hides moves to the first plan.
	h.press("z", "G", "z")
	if got := h.lists[0].selected(); got != key {
		t.Errorf("selected %s, not %s", got, key)
	}
	h.press("d", "z") // the list is out of reach
	h.press("d")
	h.see("z zen: on")

	set(active, core.PlanArchived)
	h.see("No active plans. Press z to turn zen mode off and see 4 other plans.")
	h.wellFormed()
	h.press("z")
	h.see("Drafted", "Closed · 2 plans")
}

func TestFoldedGroupsSayWhatIsInThem(t *testing.T) {
	h := start(t, 100, 30)
	h.Animate = true
	h.create(newPlan("Alpha", "one", "two"))
	for _, name := range []string{"bob", "ann"} {
		if _, err := h.Store.ClaimNext(t.Context(), name, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Store.BlockStory(t.Context(), "bob", 1, "Which color?"); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.press("g")
	h.see("▾ · Open · 1 plan")
	h.press("left")
	h.see("▸ ⠋ Open", "1 plan · needs you")
	h.hide("Alpha")
	h.wellFormed()
}

func (h harness) typeText(s string) {
	for _, r := range s {
		h.run(tea.KeyPressMsg{Text: string(r), Code: r})
	}
}

func TestStatsCountMessages(t *testing.T) {
	h := start(t, 100, 40)
	ctx := t.Context()
	h.press("3")
	h.see("Messages  0")
	if _, err := h.Store.Send(ctx, "ann", core.NewMessage{To: "bob", Subject: "quick question", Body: "Are you stuck?"}); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("Messages  1", "0 acked · 1 waiting")
	in, err := h.Store.Inbox(ctx, "bob", 0)
	if err != nil || len(in) != 1 {
		t.Fatalf("unexpected inbox %+v, %v", in, err)
	}
	if err := h.Store.Ack(ctx, "bob", []int64{in[0].ID}, "all good"); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("1 acked · 0 waiting")
}

func TestPlansShowWhatNeedsTheUser(t *testing.T) {
	h := start(t, 100, 30)
	draft := newPlan("Beta", "three")
	draft.Activate = false
	h.create(draft)
	plan := h.create(newPlan("Alpha", "one", "two"))
	ctx := t.Context()
	b, err := h.Store.ClaimNext(ctx, "bob", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Store.BlockStory(ctx, "bob", b.Story.ID, "Which color?"); err != nil {
		t.Fatal(err)
	}
	w, _, err := h.Store.ReserveWindow(ctx, core.User, plan.Waves[0].Stories[1].ID, "claude", 9)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Store.WindowClosed(ctx, w); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("Plans (3)", "draft · ", "needs you", "0 of 2 stories · needs you (2)")
	h.press("E")
	h.see("Which color?", "agent gone")
	h.wellFormed()
}

// Agents activate, pause and unblock, so the UI has no keys for that.
func TestPlansAreLeftToAgents(t *testing.T) {
	h := start(t, 120, 30)
	n := newPlan("Alpha", "one")
	n.Activate = false
	plan := h.create(n)
	h.press("a", "p", "u")
	h.see("draft")
	h.hide("activate", "pause", "unblock")
	if _, err := h.Store.SetPlanStatus(t.Context(), "bob", plan.ID, core.PlanActive); err != nil {
		t.Fatal(err)
	}
	b, err := h.Store.ClaimNext(t.Context(), "bob", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Store.BlockStory(t.Context(), "bob", b.Story.ID, "Which color?"); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.press("p", "j", "right", "j", "u", "d")
	h.see("Which color?", "ask it to unblock the story")
	h.wellFormed()
	h.press("d")
	h.see("blocked")
}

func TestRoutineActions(t *testing.T) {
	h := start(t, 120, 30)
	h.press("2")
	h.see("No routines yet")
	if _, err := h.Store.CreateRoutine(t.Context(), "ann", core.NewRoutine{Name: "Review", Schedule: "0 9 * * 1-5",
		Timezone: "Asia/Tokyo", To: "bob", Prompt: "Look at open plans"}); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("Review", "next in", "to bob · 0 9 * * 1-5 · Asia/Tokyo")
	h.press("d")
	h.see("09:00 JST", "Look at open plans", "None yet")
	h.press("x")
	h.see("Sent to bob", "sent")
	in, err := h.Store.Inbox(t.Context(), "bob", 0)
	if err != nil || len(in) != 1 {
		t.Fatalf("unexpected inbox %+v, %v", in, err)
	}
	if err := h.Store.Ack(t.Context(), "bob", []int64{in[0].ID}, "two are stuck"); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("acked · two are stuck")
	h.press("p")
	h.see("Paused Review", "○ paused")
	h.wellFormed()
	h.press("p")
	h.see("Resumed Review", "● next")
}

func TestColorsAreReadableOnALightBackground(t *testing.T) {
	luminance := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		channel := func(v uint32) float64 {
			f := float64(v) / 0xffff
			if f <= 0.04045 {
				return f / 12.92
			}
			return math.Pow((f+0.055)/1.055, 2.4)
		}
		return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(b)
	}
	p := lightPalette
	for i, c := range []color.Color{p.red, p.green, p.yellow, p.blue, p.magenta, p.cyan, p.dim} {
		// 4.5 is what WCAG asks for normal text.
		if ratio := 1.05 / (luminance(c) + 0.05); ratio < 4.5 {
			t.Errorf("color %d has contrast %.1f on white", i, ratio)
		}
	}
}

func TestFollowsTheTerminalBackground(t *testing.T) {
	t.Cleanup(func() { use(darkPalette) })
	h := start(t, 100, 30)
	h.create(newPlan("Alpha", "one"))
	dark := h.render()
	h.Update(tea.BackgroundColorMsg{Color: color.White})
	light := h.render()
	if light == dark {
		t.Error("a light background changed nothing")
	}
	if ansi.Strip(light) != ansi.Strip(dark) {
		t.Error("a light background changed the text")
	}
	if _, cmd := h.Update(tea.FocusMsg{}); cmd == nil {
		t.Error("coming back does not check the background again")
	}
	h.Update(tea.BackgroundColorMsg{Color: color.Black})
	if h.render() != dark {
		t.Error("a dark background did not bring the first colors back")
	}
}

func TestThemeSettingWinsOverTheTerminal(t *testing.T) {
	t.Cleanup(func() { use(darkPalette) })
	h := start(t, 100, 30)
	h.Theme = "light"
	if h.askBackground() != nil {
		t.Error("asked the terminal although the theme is set")
	}
	if accent != lightPalette.cyan {
		t.Error("the light colors are not in use")
	}
}

func TestStartingAgentsFromTheTree(t *testing.T) {
	h := start(t, 120, 30)
	dir := t.TempDir()
	t.Setenv("FAKE_TMUX", dir)
	t.Setenv("TMUX", dir+",1,0") // as if agenda ran in the same tmux
	t.Setenv("TMUX_PANE", "%own")
	command, err := filepath.Abs("../launch/testdata/tmux")
	if err != nil {
		t.Fatal(err)
	}
	h.Launch = launch.New(h.Store, config.Launch{Agent: "one", Max: 2, Tmux: command,
		Agents: map[string][]string{"one": {"true", "{prompt}"}, "two": {"true", "{prompt}"}}})
	stories := h.create(newPlan("Alpha", "first", "second", "third")).Waves[0].Stories

	h.press("j", "right", "j", "s")
	h.see("Start "+storyName(stories[0]), "choose the agent: one, two")
	h.wellFormed()
	h.press("down")
	h.see("Agent    two")
	h.press("down")
	h.see("Agent    one")
	h.press("up", "up", "tab")
	h.see("Agent    one")
	for _, r := range dir {
		h.press(string(r))
	}
	h.press("ctrl+s")
	h.see("Started an agent", "one-1 · window open")
	h.press("s")
	h.see("already has a window")
	h.press("o")
	h.see("Went to the window of one-1")

	open, err := h.Store.Windows(t.Context())
	if err != nil || len(open) != 1 {
		t.Fatal(open, err)
	}
	until := time.Now().Add(time.Hour)
	if err := h.Store.WindowLimited(t.Context(), open[0], until); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("one-1 · usage limit until " + until.Format("15:04"))
	h.wellFormed()

	// The rest of the wave: the folder is remembered, and the limit holds.
	h.press("j", "right", "j", "s")
	h.see("Start only task 2 of "+storyName(stories[1]), "Agent    one")
	h.press("esc", "k", "k", "k", "s")
	h.see("Opens 2 windows", dir)
	h.press("ctrl+s")
	h.see("started 1 of 2, then", "launch.max")
}

func TestAdoptingARevision(t *testing.T) {
	h := start(t, 120, 40)
	h.create(newPlan("Working", "zero"))
	draft := newPlan("Alpha", "first")
	draft.Activate = false
	plan := h.create(draft)
	better := newPlan("Better", "second", "third")
	better.Activate = false
	if _, err := h.Store.ProposeRevision(t.Context(), "critic", plan.ID, core.NewRevision{Summary: "Too thin", Plan: &better}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Store.ProposeRevision(t.Context(), "skeptic", plan.ID, core.NewRevision{Summary: "Not convinced"}); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("under review", "3 revisions")
	h.press("g", "j", "right", "j")
	h.see("Revisions", "1. Wave of Alpha")
	h.hide("Revision 1")
	if s := h.screen(); strings.Index(s, "Revisions") > strings.Index(s, "1. Wave of Alpha") {
		t.Error("the revisions are not above the waves")
	}
	h.press("d")
	h.see("Revision 1", "Too thin")
	h.press("d", "enter", "j", "j", "j")
	h.see("Revision 1", "critic", "Too thin", "critique only")
	h.press("a")
	h.see("only a critique")
	h.press("k", "d")
	h.see("Critique and changes", "Wave 1. Wave of Better", "third")
	h.wellFormed()
	h.press("d", "s")
	h.see("Agents work on the final plan")

	// The breakdown: critique, waves, stories, and the whole story.
	h.press("enter")
	h.see("Critique and changes", "1. Wave of Better")
	h.hide("third")
	h.press("j", "enter")
	h.see("Revision 2 of Alpha", "Too thin")
	h.press("d", "j", "enter")
	h.see("second", "third")
	h.wellFormed()
	h.press("d")
	h.see("wave in revision 2")
	h.press("d", "j", "j", "enter")
	h.see("story in revision 2", "details of third", "Acceptance criteria", "criterion", "real test", "task of third")
	h.wellFormed()
	h.press("d", "a")
	h.see("Make revision 2 of ALP Alpha final")
	h.wellFormed()
	h.press("ctrl+s")
	h.see("Revision 2 is now the final plan", "Better", "Revision 4", "0 of 2 stories")
	h.hide("under review")
	h.press("a")
	h.see("final already")

	// Revisions stay readable once the work has started.
	if _, err := h.Store.SetPlanStatus(t.Context(), core.User, plan.ID, core.PlanActive); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("revision 4 is final", "Revision 1", "Critique and changes", "third")
}

func TestHumanChecksInTheTree(t *testing.T) {
	h := start(t, 120, 50)
	n := newPlan("Alpha", "first")
	n.Waves[0].HumanChecks = []core.NewHumanCheck{{Title: "The globe spins", Setup: []string{"npm run dev"},
		Steps: []string{"open localhost"}, Confirm: []string{"it turns east"}, Teardown: []string{"stop the server"}}}
	n.Waves = append(n.Waves, newPlan("later", "second").Waves...)
	plan := h.create(n)
	h.press("j", "enter", "j", "j")
	h.see("The globe spins", "human check · pending")
	h.hide("npm run dev")
	h.press("enter")
	h.see("Set up", "1. npm run dev", "Validate", "1. open localhost", "Confirm that", "1. it turns east", "Tear down", "1. stop the server")
	h.wellFormed()
	h.press("v")
	h.see("cannot be checked yet")
	h.press("j", "enter")
	h.hide("npm run dev")
	h.press("d")
	h.see("npm run dev", "You will be asked when every story")
	h.press("d")

	if _, err := h.Store.CancelStory(t.Context(), "w", plan.Waves[0].Stories[0].ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.see("waiting for you")
	h.press("v")
	h.see("Check: The globe spins", "Result   passed")
	h.press("down", "ctrl+s")
	h.see("say what was wrong")
	h.press("tab", "w", "e", "s", "t", "ctrl+s")
	h.see("Recorded: failed", "human check · failed · west")
	h.press("v", "ctrl+s")
	h.see("Recorded: passed", "human check · passed", "finished")
	h.hide("waiting for you")
	h.wellFormed()

	// A revision shows them the same way.
	n.Activate, n.Title = false, "Beta"
	beta := h.create(n)
	if _, err := h.Store.ProposeRevision(t.Context(), "critic", beta.ID, core.NewRevision{Summary: "fine"}); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.press("g", "j", "enter", "j", "enter", "j")
	h.press("enter")
	h.press("j", "j", "enter", "j", "j", "enter")
	h.see("human check", "1. it turns east")
	h.press("d")
	h.see("human check in revision 1", "stop the server")
	h.wellFormed()
}

func TestLinksAndAttribution(t *testing.T) {
	h := start(t, 120, 50)
	plan := h.create(newPlan("Alpha", "first"))
	id, ctx := plan.Waves[0].Stories[0].ID, t.Context()
	if err := h.Store.Introduce(ctx, "w", "claude", "opus"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Store.ClaimStory(ctx, "w", id, false); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.press("j", "enter", "j")
	h.see("w (opus)")
	h.press("L")
	h.see("Link for "+storyName(plan.Waves[0].Stories[0]), "Address", "Title")
	h.typeText("nonsense")
	h.press("ctrl+s")
	h.see("not a complete address", "Link for "+storyName(plan.Waves[0].Stories[0])) // still open
	h.press("esc", "L")
	h.typeText("https://github.com/o/r/pull/7")
	h.press("tab", "tab", "tab")
	h.typeText("The fix")
	h.press("ctrl+s")
	h.see("Added the link", "1 link")
	h.press("enter")
	h.see("The fix", "pull request", "https://github.com/o/r/pull/7")
	h.press("d")
	h.see("Worked on by", "w (claude, opus)", "added by user")
	h.wellFormed()
	h.press("d", "j", "j", "d")
	h.see("Address", "Part of")
	h.press("d", "x")
	h.see("Removed the link The fix")
	h.press("j")
	h.hide("The fix")

	h.press("g", "j", "R")
	h.typeText("git@github.com:o/r.git")
	h.press("tab")
	h.typeText("main")
	h.press("ctrl+s")
	h.see("Saved the repository", "Repository and links", "git@github.com:o/r.git · main")
	h.press("x")
	h.see("Select a link")
	h.wellFormed()
}

func TestChoosingTheTmuxSession(t *testing.T) {
	h := start(t, 120, 30)
	dir := t.TempDir()
	t.Setenv("FAKE_TMUX", dir)
	t.Setenv("TMUX", dir+",1,0")
	t.Setenv("TMUX_PANE", "%own")
	command, err := filepath.Abs("../launch/testdata/tmux")
	if err != nil {
		t.Fatal(err)
	}
	h.Launch = launch.New(h.Store, config.Launch{Agent: "one", Max: 2, Tmux: command,
		Agents: map[string][]string{"one": {"true", "{prompt}"}}})
	plan := h.create(newPlan("Alpha", "first", "second"))
	if err := h.Store.SetPlanFolder(t.Context(), plan.ID, dir); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.press("j", "right", "j", "s")
	h.see("Session  this one")
	h.press("tab", "tab", "x", "ctrl+s")
	h.see("the session is") // the form stays open
	h.press("down")
	h.see("Session  this one")
	h.press("down")
	h.see("Session  plan-1")
	h.wellFormed()
	h.see("Plans 4/", "Alpha") // the list stays in view behind the form
	for _, size := range [][2]int{{200, 60}, {80, 24}, {60, 16}, {45, 12}, {30, 8}, {120, 30}} {
		h.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		h.see("Agent ", "Folder ")
		h.wellFormed()
	}
	h.press("ctrl+s")
	h.see("Started an agent")
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || !strings.Contains(string(calls), "-s plan-1") {
		t.Errorf("not in the plan's session: %v\n%s", err, calls)
	}

	// Outside tmux there is nothing to choose.
	t.Setenv("TMUX", "")
	h.press("k", "s")
	h.see("Agent    one")
	h.hide("Session  ")
}

func TestStartingWithoutAgentsSaysWhatIsMissing(t *testing.T) {
	h := start(t, 120, 30)
	h.Launch = launch.New(h.Store, config.Launch{Agent: "claude", Max: 2, Tmux: "true"})
	h.create(newPlan("Alpha", "first"))
	h.press("j", "right", "j", "s")
	h.see("no agents are set up", "[launch.agents]")
	h.hide("Start ALP-1")
	h.wellFormed()
}

func TestKeysThatStartOneAgent(t *testing.T) {
	h := start(t, 120, 50)
	dir := t.TempDir()
	t.Setenv("FAKE_TMUX", dir)
	t.Setenv("TMUX", dir+",1,0")
	t.Setenv("TMUX_PANE", "%own")
	command, err := filepath.Abs("../launch/testdata/tmux")
	if err != nil {
		t.Fatal(err)
	}
	h.Launch = launch.New(h.Store, config.Launch{Agent: "one", Max: 5, Tmux: command,
		Agents: map[string][]string{"one": {"true", "{prompt}"}, "two": {"true", "{prompt}"}, "gone": {"no-such-program", "{prompt}"}},
		Keys:   map[string]string{"t": "two", "w": "gone", "y": "", "A": "one"}})
	plan := h.create(newPlan("Alpha", "first", "second"))
	h.press("?")
	h.see("on a story or task: A one, t two, w gone")
	h.hide("claude", "codex", "{starts}")
	h.wellFormed()

	// The keys do nothing in the list, and the first start needs a folder.
	h.press("x", "j", "right", "j", "t")
	h.hide("Start ALP-1", "t two")
	h.press("s")
	h.see("Start ALP-1 first", "Start now: ", "A one, t two. Up and down")
	h.hide("w gone") // not installed
	h.wellFormed()
	h.press("z", "w")
	h.see("Agent    one")
	h.press("t")
	h.see("say which folder", "Agent    two") // still open
	h.press("tab", "t")
	h.see("Folder   t") // only the agent has keys
	h.press("esc")
	if err := h.Store.SetPlanFolder(t.Context(), plan.ID, dir); err != nil {
		t.Fatal(err)
	}
	h.refresh()
	h.press("d", "d")
	h.hide("o window") // there is none yet
	h.press("s", "t")
	h.see("Started an agent", "two-1")
	h.hide("Start ALP-1")
	h.press("d", "d")
	h.see("s start  o window  z zen: off")
	h.press("j")
	h.hide("o window") // the other story has none
	h.press("k")

	// Several agents can share a plan, so there the names are typed.
	h.press("k", "k", "s", "t")
	h.see("Start ALP Alpha", "Agent    onet")
}

func TestStats(t *testing.T) {
	h := start(t, 100, 40)
	h.press("3")
	h.see("Plans  0 · none yet", "Tool calls  0", "no recent problems", "Stats 1/10")

	ctx := t.Context()
	p := h.create(newPlan("Alpha", "one", "two", "three"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"bob", "ann"} {
		must(h.Store.Seen(ctx, name))
	}
	for _, st := range p.Waves[0].Stories[:2] {
		_, err := h.Store.ClaimStory(ctx, "bob", st.ID, false)
		must(err)
		if st.Title == "two" {
			break // stays in progress
		}
		_, err = h.Store.UpdateTasks(ctx, "bob", st.ID, []core.TaskUpdate{{ID: st.Tasks[0].ID, Status: core.TaskDone}}, nil)
		must(err)
		_, err = h.Store.RecordChecks(ctx, "bob", st.ID, []core.CheckResult{{ID: st.Acceptance[0].ID, Passed: true, Evidence: "x"}})
		must(err)
		_, err = h.Store.CompleteStory(ctx, "bob", st.ID, "did it")
		must(err)
		_, err = h.Store.RecordChecks(ctx, "bob", st.ID, []core.CheckResult{{ID: st.PostSuccess[0].ID, Passed: true, Evidence: "x"}})
		must(err)
	}
	must(h.Store.CountCall(ctx, "bob", "claim_story", false))
	must(h.Store.CountCall(ctx, "bob", "claim_story", true))
	h.refresh()
	h.see("Plans  1 · 1 active", "1 of 3 done, 33%", "1 done · 1 in progress · 1 to do",
		"2 passed · 4 pending", "1 today · 1 in 7 days · typically under 1m",
		"Tool calls  2", "2 today · 2 in 7 days · 1 refused", "2 active · 1 holding stories")
	h.wellFormed()

	// Every row has details that fit.
	for range h.lists[h.tab].rows {
		h.press("d")
		h.see("Details")
		h.wellFormed()
		h.press("d", "j")
	}
	h.press("g", "j", "j", "j", "j", "j", "d")
	h.see("Counted since", "Last 14 days", "By tool", "claim_story", "By agent", "1 refused")
	h.press("d")

	// Archiving keeps what was finished and drops what never will be.
	_, err := h.Store.SetPlanStatus(ctx, "bob", p.ID, core.PlanArchived)
	must(err)
	h.refresh()
	h.see("1 of 1 done, 100%")
}

func TestStatsShowProblemsInTheLog(t *testing.T) {
	h := start(t, 100, 40)
	f, err := logfile.Open(h.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	log := slog.New(slog.NewJSONHandler(f, &slog.HandlerOptions{Level: slog.LevelDebug}))
	log.Debug("tool called", "tool", "list_plans")
	log.Warn("tool refused", "agent", "bob", "error", "evil\x1b[2J\nsecond line")
	h.press("3", "G")
	h.see("Server log · 1 warning")
	h.press("d")
	h.see("tool refused", "error=evil second line")
	h.hide("list_plans")
	h.wellFormed()
}

func TestSaysWhyTheServerIsOff(t *testing.T) {
	h := start(t, 100, 30)
	h.Problem = func() string { return "server: address already in use" }
	h.refresh()
	h.see("server off", "address already in use")
	h.wellFormed()
}

func TestTabsFitNextToTheAddress(t *testing.T) {
	h := start(t, 80, 24)
	h.Addr = "127.0.0.1:7777"
	h.data.server = true
	h.see("3 Stats", "● 127.0.0.1:7777")
	for range 12 { // a longer count needs the room
		n := newPlan("Alpha", "one")
		n.Activate = false
		h.create(n)
	}
	h.refresh()
	h.data.server = true
	h.see("Plans (12)", "3 Stats")
	h.wellFormed()
}

func TestHeaderCountsActiveAgents(t *testing.T) {
	h := start(t, 100, 24)
	h.Addr = "127.0.0.1:7777"
	h.data.server = true
	h.hide("active")
	for _, name := range []string{"ann", "bob"} {
		if err := h.Store.Seen(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	h.refresh()
	h.hide("active") // the server is off, so nobody can call
	h.data.server = true
	h.see("2 agents active ● 127.0.0.1:7777")
	h.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
	h.see("3 Stats", "2 agents active ●")
	h.hide("● 127.0.0.1:7777")
	h.wellFormed()

	h.data.agents[0].LimitedUntil = h.now.Add(time.Hour)
	h.see("1 agent active")
	h.now = h.now.Add(activeFor + time.Second)
	h.hide("active")
}
