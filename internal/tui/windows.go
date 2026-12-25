package tui

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/launch"
)

// window returns the open window of a story, or nil.
func (a *app) window(storyID int64) *core.Window {
	for _, w := range a.data.windows {
		if w.StoryID == storyID {
			return w
		}
	}
	return nil
}

func (a *app) windowFact(st *core.Story) string {
	w := a.window(st.ID)
	switch {
	case w == nil:
		return ""
	case !w.LimitedUntil.IsZero():
		return limitedFact(a, w.LimitedUntil)
	}
	return "window open"
}

// limitedFact says when an agent that hit its usage limit goes on.
func limitedFact(a *app, until time.Time) string {
	until = until.Local()
	if !until.After(a.now) {
		return yellow.Render("usage limit over")
	}
	at := until.Format("15:04")
	if until.Sub(a.now) > 18*time.Hour {
		at = until.Format("Mon 15:04")
	}
	return yellow.Render("usage limit until " + at)
}

var kinds = map[byte]launch.Kind{planKey: launch.Plan, waveKey: launch.Wave, storyKey: launch.Story, taskKey: launch.Task}

// startForm asks how to start agents on the selected row: on a story, on one
// task, or on every story that is ready in a wave or plan. With an agent named,
// it starts that one on a story or task without asking, if the plan has a
// folder.
func (a *app) startForm(selected, with string) tea.Cmd {
	kind, id := parseKey(selected)
	if kind == revisionKey {
		return a.say("Agents work on the final plan. Press a to make this revision final.")
	}
	if kind == humanKey {
		return a.say("This check is for you. Press v to record what you saw.")
	}
	plan, st := a.find(selected)
	if plan == nil || a.Launch == nil {
		return a.say("Select a plan, wave, story or task to start an agent on it.")
	}
	if st != nil && a.window(st.ID) != nil {
		return a.say("This story already has a window. Press o to go to it, or close it to start another agent.")
	}
	targets, err := launch.Targets(a.data.plans, kinds[kind], id)
	if err != nil {
		return a.do("", func() error { return err })
	}
	const here = "this one"
	inTmux, own := launch.InTmux(), launch.SessionName(plan.ID)
	start := func(notice string, agents []string, folder, extra, session string) tea.Cmd {
		return a.do(notice, func() error {
			if session != here && session != own {
				return fmt.Errorf("the session is %q or %q, not %q", here, own, session)
			}
			_, err := a.Launch.Start(a.ctx, launch.Request{Actor: core.User, Targets: targets,
				Agents: agents, Folder: folder, Extra: extra, OwnSession: session == own})
			return err
		})
	}
	if with != "" && st != nil && plan.Folder != "" {
		return start(fmt.Sprintf("Started %s on %s", with, storyName(st)), []string{with}, "", "", here)
	}
	title := "Start " + planName(plan)
	switch {
	case kind == taskKey:
		title = fmt.Sprintf("Start only task %d of %s", id, storyName(st))
	case st != nil:
		title = "Start " + storyName(st)
	}
	var names []string
	for _, agent := range a.Launch.Agents() {
		if agent.Found {
			names = append(names, agent.Name)
		}
	}
	hint := "None of the agents is installed. See [launch.agents] in the config file."
	agent := cmp.Or(with, a.Launch.Default)
	if len(names) > 0 {
		hint = "Up and down choose the agent: " + strings.Join(names, ", ")
		if with == "" && !slices.Contains(names, agent) {
			agent = names[0]
		}
	}
	if len(targets) > 1 {
		hint = fmt.Sprintf("Opens %d windows; agents separated by commas take turns. %s", len(targets), hint)
	}
	f := newForm(title, hint,
		func(fields []string, extra string) tea.Cmd {
			notice := "Started an agent in a new window"
			if len(targets) > 1 {
				notice = fmt.Sprintf("Started %d agents in new windows", len(targets))
			}
			session := here
			if inTmux {
				session = strings.TrimSpace(fields[2])
			}
			return start(notice, strings.Split(fields[0], ","), strings.TrimSpace(fields[1]), extra, session)
		}).choice("Agent", agent, names).field("Folder", plan.Folder)
	if inTmux { // elsewhere there is only the plan's session
		f.choice("Session", here, []string{here, own})
	}
	var cmd tea.Cmd
	a.form, cmd = f.openAt(0)
	a.form.body.Placeholder = "Anything else the agent should know"
	return cmd
}

// startHints lists the keys that start one agent, for the agents that are
// installed. It looks for them on disk, so it does not belong in the update
// loop.
func startHints(l *launch.Launcher) string {
	if l == nil {
		return ""
	}
	found := map[string]bool{}
	for _, agent := range l.Agents() {
		found[agent.Name] = agent.Found
	}
	upper := func(key string) int { // capitals go last
		if key != strings.ToLower(key) {
			return 1
		}
		return 0
	}
	keys := slices.SortedFunc(maps.Keys(l.Keys), func(x, y string) int {
		return cmp.Or(upper(x)-upper(y), cmp.Compare(x, y))
	})
	var hints strings.Builder
	for _, key := range keys {
		if name := l.Keys[key]; found[name] {
			hints.WriteString(key + " " + name + "  ")
		}
	}
	return hints.String()
}

// attachMsg asks to hand the terminal to a command until it ends.
type attachMsg struct{ cmd *exec.Cmd }

func (a *app) showWindow(selected string) tea.Cmd {
	_, st := a.find(selected)
	if st == nil || a.window(st.ID) == nil {
		return a.say("Select a story with an open window.")
	}
	w := a.window(st.ID)
	return func() tea.Msg {
		if a.Launch == nil {
			return doneMsg{err: errors.New("tmux is not set up")}
		}
		attach, err := a.Launch.Show(a.ctx, w)
		if err == nil && attach != nil {
			return attachMsg{attach}
		}
		return doneMsg{"Went to the window of " + w.Agent, err}
	}
}
