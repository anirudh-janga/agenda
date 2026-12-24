package tui

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

// Only what is under way moves: work that an agent is doing, and what the user
// is waiting for. Everything else keeps still, so that motion means something.

const (
	// frameTime is how long each frame shows. At 120ms, the 10 frames of the
	// spinner take 1.2s to go around.
	frameTime = 120 * time.Millisecond
	// pulseHold is how many frames each half of a pulse lasts: 5 make 0.6s, so
	// a pulse is as long as a turn of the spinner but calmer.
	pulseHold = 5
)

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

// pulseFrames alternate slowly, for agents that are testing their result.
var pulseFrames = slices.Concat(
	slices.Repeat([]string{bullseye}, pulseHold),
	slices.Repeat([]string{fisheye}, pulseHold),
)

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
	for _, plan := range a.data.plans {
		for _, w := range plan.Waves {
			for _, st := range w.Stories {
				if a.working(st) {
					return true
				}
			}
		}
	}
	return false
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

// storyMark is the glyph of a story, moving while an agent works on it.
func (a *app) storyMark(st *core.Story) string { return a.mark(st.Status, a.working(st)) }

// taskMark is the glyph of a task in st, moving while an agent works on it.
func (a *app) taskMark(st *core.Story, t *core.Task) string {
	return a.mark(t.Status, t.Status == core.TaskDoing && a.working(st))
}

func (a *app) mark(status string, moving bool) string {
	if !a.Animate || !moving {
		return glyph(status)
	}
	frames := spinnerFrames
	if status == core.StoryVerifying {
		frames = pulseFrames
	}
	return looks[status].style.Render(frames[a.frame%len(frames)])
}

// wait is a line that says what the user is waiting for.
func (a *app) wait(what string) string {
	if !a.Animate {
		return what
	}
	return cyan.Render(spinnerFrames[a.frame%len(spinnerFrames)]) + " " + what
}
