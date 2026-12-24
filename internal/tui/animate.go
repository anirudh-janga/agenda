package tui

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

// Only what is under way moves: work that an agent is doing, and what the user
// is waiting for. Everything else keeps still, so that motion means something.

// frameTime is how long each frame shows. At 120ms, the 10 frames of the
// spinner take 1.2s to go around.
const frameTime = 120 * time.Millisecond

// spinnerFrames are Braille patterns (U+2800 to U+28FF), named by the numbers
// of their raised dots. In turn, they seem to run around the cell.
var spinnerFrames = []string{
	"⠋", // U+280B dots 1, 2, 4
	"⠙", // U+2819 dots 1, 4, 5
	"⠹", // U+2839 dots 1, 4, 5, 6
	"⠸", // U+2838 dots 4, 5, 6
	"⠼", // U+283C dots 3, 4, 5, 6
	"⠴", // U+2834 dots 3, 5, 6
	"⠦", // U+2826 dots 2, 3, 6
	"⠧", // U+2827 dots 1, 2, 3, 6
	"⠇", // U+2807 dots 1, 2, 3
	"⠏", // U+280F dots 1, 2, 3, 4
}

// frameMsg asks for the next frame.
type frameMsg struct{}

func nextFrame() tea.Cmd {
	return tea.Tick(frameTime, func(time.Time) tea.Msg { return frameMsg{} })
}

// animate starts the animation if something is under way and it is not running
// yet. It stops by itself, so an idle agenda does not redraw.
func (a *app) animate() tea.Cmd {
	if !a.Animate || a.animating || !a.busy() {
		return nil
	}
	a.animating = true
	return nextFrame()
}

// busy reports whether anything that moves is under way.
func (a *app) busy() bool {
	if !a.loaded && a.err == nil || a.form != nil && a.form.sending {
		return true
	}
	return slices.ContainsFunc(a.data.plans, a.workingIn)
}

// working reports whether an agent is at work on a story, as far as agenda
// knows. It is not when its window was closed or it ran into its usage limit.
func (a *app) working(st *core.Story) bool {
	if st.Status != core.StoryInProgress && st.Status != core.StoryVerifying || st.AgentGone {
		return false
	}
	w := a.window(st.ID)
	return w == nil || w.LimitedUntil.IsZero()
}

// workingIn reports whether an agent is at work on any story of a plan.
func (a *app) workingIn(plan *core.Plan) bool {
	return slices.ContainsFunc(plan.Waves, func(w *core.Wave) bool { return slices.ContainsFunc(w.Stories, a.working) })
}

// storyMark is the glyph of a story, moving while an agent works on it.
func (a *app) storyMark(st *core.Story) string { return a.mark(st.Status, a.working(st)) }

// taskMark is the glyph of a task in st, moving while an agent works on it.
func (a *app) taskMark(st *core.Story, t *core.Task) string {
	return a.mark(t.Status, t.Status == core.TaskDoing && a.working(st))
}

// waveMark is the glyph of a wave, moving while an agent works in it.
func (a *app) waveMark(plan *core.Plan, w *core.Wave) string {
	return a.mark(plan.State(w), slices.ContainsFunc(w.Stories, a.working))
}

// planMark is the glyph of a plan, moving while an agent works in it.
func (a *app) planMark(plan *core.Plan) string {
	return a.mark(plan.Status, a.workingIn(plan))
}

// mark is the glyph of a status, or the spinner in its color.
func (a *app) mark(status string, moving bool) string {
	if !a.Animate || !moving {
		return glyph(status)
	}
	return looks[status].style.Render(a.spinner())
}

func (a *app) spinner() string { return spinnerFrames[a.frame%len(spinnerFrames)] }

// wait is a line that says what the user is waiting for.
func (a *app) wait(what string) string {
	if !a.Animate {
		return what
	}
	return cyan.Render(a.spinner()) + " " + what
}
