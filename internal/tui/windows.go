package tui

import (
	"encoding/base64"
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
// task, or on every story that is ready in a wave or plan.
func (a *app) startForm(selected string) tea.Cmd {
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
	title := "Start " + planName(plan)
	switch {
	case kind == taskKey:
		title = fmt.Sprintf("Start only task %d of %s", id, storyName(st))
	case st != nil:
		title = "Start " + storyName(st)
	}
	var names, starts []string
	keys := map[string]string{} // of the agents that are installed
	agents := a.Launch.Agents()
	if len(agents) == 0 {
		return a.say(launch.ErrNoAgents.Error())
	}
	for _, agent := range agents {
		if !agent.Found {
			continue
		}
		names = append(names, agent.Name)
		for _, key := range slices.Sorted(maps.Keys(a.Launch.Keys)) {
			if a.Launch.Keys[key] == agent.Name {
				keys[key] = agent.Name
				starts = append(starts, key+" "+agent.Name)
			}
		}
	}
	hint := "None of the agents is installed. See [launch.agents] in the config file."
	agent := a.Launch.Default
	if len(names) > 0 {
		hint = "Up and down choose the agent: " + strings.Join(names, ", ")
		if !slices.Contains(names, agent) {
			agent = names[0]
		}
	}
	// Several agents can share a plan or a wave, so their names are typed there.
	single := kind == storyKey || kind == taskKey
	if single && len(keys) > 0 {
		hint = "Start now: " + strings.Join(starts, ", ") + ". Up and down also choose."
	}
	if len(targets) > 1 {
		hint = fmt.Sprintf("Opens %d windows; agents separated by commas take turns. %s", len(targets), hint)
	}
	const here = "this one"
	inTmux, own := a.Launch.Terminal() == core.TerminalTmux && launch.InTmux(), launch.SessionName(plan.ID)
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
			return a.do(notice, func() error {
				if session != here && session != own {
					return fmt.Errorf("the session is %q or %q, not %q", here, own, session)
				}
				_, err := a.Launch.Start(a.ctx, launch.Request{Actor: core.User, Targets: targets,
					Agents: strings.Split(fields[0], ","), Folder: strings.TrimSpace(fields[1]), Extra: extra,
					OwnSession: session == own})
				return err
			})
		}).choice("Agent", agent, names).field("Folder", plan.Folder)
	if inTmux { // elsewhere there is only the plan's session
		f.choice("Session", here, []string{here, own})
	}
	if single {
		f.keys = keys
	}
	var cmd tea.Cmd
	a.form, cmd = f.openAt(0)
	a.form.body.Placeholder = "Anything else the agent should know"
	return cmd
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
			return doneMsg{err: errors.New("launching agents is not set up")}
		}
		attach, err := a.Launch.Show(a.ctx, w)
		if err == nil && attach != nil {
			return attachMsg{attach}
		}
		return doneMsg{"Went to the window of " + w.Agent, err}
	}
}

const clearStatus = "\x1b]7501;state=clear\x1b\\"

// status tells a Rex terminal how the plans are doing, with the Program Status
// Protocol: https://www.superlogical.com/rex/docs/build/program-status
func (a *app) status() string {
	report := func(state, msg string) string {
		return fmt.Sprintf("\x1b]7501;state=%s:app=agenda:msg=%s\x1b\\", state,
			base64.StdEncoding.EncodeToString([]byte(msg)))
	}
	running, closed, total := 0, 0, 0
	var blocked []string
	for _, p := range a.data.plans {
		if p.Status != core.PlanActive {
			continue
		}
		c, t := p.Progress()
		closed, total = closed+c, total+t
		for _, w := range p.Waves {
			for _, st := range w.Stories {
				switch st.Status {
				case core.StoryBlocked:
					blocked = append(blocked, st.Title)
				case core.StoryInProgress, core.StoryVerifying:
					running++
				}
			}
		}
	}
	switch n := a.waiting(); {
	case len(blocked) == 1:
		return report("blocked:kind=question", "Blocked: "+shortStatus(blocked[0]))
	case len(blocked) > 1:
		return report("blocked:kind=question", fmt.Sprintf("%s blocked", count(len(blocked), "story")))
	case n > 0:
		return report("blocked:kind=question", count(n, "item")+" waiting for you")
	case running > 0:
		return report(fmt.Sprintf("working:progress=%d", closed*100/total), count(running, "story")+" in progress")
	}
	return report("idle", "Nothing in progress")
}

// shortStatus keeps a status well under the protocol's limit of 2048 bytes.
func shortStatus(s string) string {
	if r := []rune(oneLine(s)); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return oneLine(s)
}
