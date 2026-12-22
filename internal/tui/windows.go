package tui

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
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

// startForm asks how to start agents on the selected story, or on every story
// that is ready in the selected wave or plan.
func (a *app) startForm(selected string) tea.Cmd {
	plan, st := a.find(selected)
	if plan == nil || a.Launch == nil {
		return a.say("Select a story to start an agent on it.")
	}
	var stories []*core.Story
	title := "Start " + oneLine(plan.Title)
	if st != nil {
		if a.window(st.ID) != nil {
			return a.say("This story already has a window. Press o to go to it.")
		}
		stories, title = []*core.Story{st}, "Start "+oneLine(st.Title)
	} else {
		kind, id := parseKey(selected)
		if cur := plan.CurrentWave(); kind == planKey || cur != nil && cur.ID == id {
			stories = plan.ReadyStories()
		}
	}
	if len(stories) == 0 {
		return a.say("Nothing here is ready to start. The plan must be active and the wave open.")
	}
	var names []string
	for _, agent := range a.Launch.Agents() {
		if agent.Found {
			names = append(names, agent.Name)
		}
	}
	hint := "None of the agents is installed. See [launch.agents] in the config file."
	if len(names) > 0 {
		hint = "Installed: " + strings.Join(names, ", ")
	}
	if len(stories) > 1 {
		hint = fmt.Sprintf("Opens %d windows; several agents take turns. %s", len(stories), hint)
	}
	var cmd tea.Cmd
	a.form, cmd = newForm(title, hint,
		func(fields []string, extra string) tea.Cmd {
			agents := strings.Split(fields[0], ",")
			notice := "Started an agent in a new window"
			if len(stories) > 1 {
				notice = fmt.Sprintf("Started %d agents in new windows", len(stories))
			}
			return a.do(notice, func() error {
				for i, st := range stories {
					_, err := a.Launch.Start(a.ctx, launch.Request{Actor: core.User, StoryID: st.ID,
						Agent: strings.TrimSpace(agents[i%len(agents)]), Folder: strings.TrimSpace(fields[1]), Extra: extra})
					if err != nil && i > 0 {
						return fmt.Errorf("started %d of %d, then: %w", i, len(stories), err)
					} else if err != nil {
						return err
					}
				}
				return nil
			})
		}).field("Agent", a.Launch.Default).field("Folder", plan.Folder).open()
	a.form.body.Placeholder = "Anything else the agent should know"
	return cmd
}

func (a *app) showWindow(selected string) tea.Cmd {
	_, st := a.find(selected)
	if st == nil || a.window(st.ID) == nil {
		return a.say("Select a story with an open window.")
	}
	w := a.window(st.ID)
	return a.do("Went to the window of "+w.Agent, func() error {
		if a.Launch == nil {
			return errors.New("Rex is not set up")
		}
		return a.Launch.Show(a.ctx, w)
	})
}

// inRex reports whether agenda runs in a Rex terminal, which shows a program's
// status on its tab.
func inRex() bool { return os.Getenv("REX_BLOCK") != "" }

const clearStatus = "\x1b]7501;state=clear\x1b\\"

// status tells the terminal how the plans are doing, with the Program Status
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
		return report("blocked:kind=question", "Blocked: "+short(blocked[0]))
	case len(blocked) > 1:
		return report("blocked:kind=question", fmt.Sprintf("%s blocked", count(len(blocked), "story")))
	case n > 0:
		return report("blocked:kind=question", count(n, "message")+" waiting for you")
	case running > 0:
		return report(fmt.Sprintf("working:progress=%d", closed*100/total), count(running, "story")+" in progress")
	}
	return report("idle", "Nothing in progress")
}

// short keeps a status well under the protocol's limit of 2048 bytes.
func short(s string) string {
	if r := []rune(oneLine(s)); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return oneLine(s)
}
