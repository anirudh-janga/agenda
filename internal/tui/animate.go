package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

// Only what is under way moves: work that an agent is doing, and what the user
// is waiting for. Everything else keeps still, so that motion means something.

// frameTime is how long each frame of an animation shows.
const frameTime = 120 * time.Millisecond

var (
	spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	// pulseFrames change slowly, for agents that are testing their result.
	pulseFrames = []string{"◎", "◎", "◎", "◎", "◎", "◉", "◉", "◉", "◉", "◉"}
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
