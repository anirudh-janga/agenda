package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

// Row keys are a letter for the kind followed by the ID.
const (
	planKey  = 'p'
	waveKey  = 'w'
	storyKey = 's'
	taskKey  = 't'
)

func makeKey(kind byte, id int64) string { return fmt.Sprintf("%c%d", kind, id) }

func parseKey(key string) (kind byte, id int64) {
	if key == "" {
		return 0, 0
	}
	id, _ = strconv.ParseInt(key[1:], 10, 64)
	return key[0], id
}

// planFilters are the sets of plans that "f" cycles through.
var planFilters = []struct {
	name     string
	statuses string
}{
	{"open", "draft active paused"},
	{"done", "done"},
	{"archived", "archived"},
	{"all", "draft active paused done archived"},
}

// plans is the tree of plan, wave, story and task.
type plans struct {
	filter int
	// open holds what the user opened or closed. Anything else has its default:
	// active plans are open and the rest is closed.
	open map[string]bool
}

func newPlans() *plans { return &plans{open: map[string]bool{}} }

func (p *plans) name() string { return "Plans" }
func (p *plans) hints() string {
	return "←→ close/open  a activate  p pause  u unblock  f show: " + planFilters[p.filter].name
}

func (p *plans) empty(a *app) string {
	if len(a.data.plans) > 0 {
		return fmt.Sprintf("No %s plans. Press f to see others.", planFilters[p.filter].name)
	}
	return "No plans yet.\n\nPlans are written by agents. Start the server with \"agenda serve\", connect an agent to http://" +
		a.Addr + "/mcp and ask it to plan something. It will appear here."
}

func (a *app) isOpen(key string) bool {
	p := a.screens[0].(*plans)
	if open, ok := p.open[key]; ok {
		return open
	}
	kind, id := parseKey(key)
	if kind != planKey {
		return false
	}
	for _, plan := range a.data.plans {
		if plan.ID == id {
			return plan.Status == core.PlanActive
		}
	}
	return false
}

func (p *plans) rows(a *app) []row {
	var rows []row
	for _, plan := range a.data.plans {
		if !strings.Contains(planFilters[p.filter].statuses, plan.Status) {
			continue
		}
		closed, total := plan.Progress()
		key := makeKey(planKey, plan.ID)
		rows = append(rows, row{key: key, branch: true,
			left:  glyph(plan.Status) + " " + bold.Render(oneLine(plan.Title)),
			right: bar(closed, total, 8) + fmt.Sprintf(" %d/%d", closed, total)})
		if !a.isOpen(key) {
			continue
		}
		for _, w := range plan.Waves {
			closed, total := w.Progress()
			key, style := makeKey(waveKey, w.ID), plain
			if plan.State(w) == core.WaveLocked {
				style = dim
			}
			rows = append(rows, row{key: key, depth: 1, branch: true,
				left:  glyph(plan.State(w)) + " " + style.Render(fmt.Sprintf("%d. %s", w.Position, oneLine(w.Title))),
				right: dim.Render(fmt.Sprintf("%d/%d", closed, total))})
			if !a.isOpen(key) {
				continue
			}
			for _, st := range w.Stories {
				key, right := makeKey(storyKey, st.ID), ""
				if st.Assignee != "" && !st.Closed() {
					right = dim.Render(oneLine(st.Assignee))
				}
				rows = append(rows, row{key: key, depth: 2, branch: len(st.Tasks) > 0,
					left: glyph(st.Status) + " " + style.Render(oneLine(st.Title)), right: right})
				if !a.isOpen(key) {
					continue
				}
				for _, t := range st.Tasks {
					rows = append(rows, row{key: makeKey(taskKey, t.ID), depth: 3, left: glyph(t.Status) + " " + style.Render(oneLine(t.Title))})
				}
			}
		}
	}
	return rows
}

func (p *plans) key(a *app, key, selected string) tea.Cmd {
	l := &a.lists[a.tab]
	switch key {
	case "a", "p":
		status := map[string]string{"a": core.PlanActive, "p": core.PlanPaused}[key]
		if plan, _ := a.find(selected); plan != nil {
			return a.do(fmt.Sprintf("%s is now %s", oneLine(plan.Title), status), func() error {
				_, err := a.Store.SetPlanStatus(a.ctx, core.User, plan.ID, status)
				return err
			})
		}
	case "u":
		_, st := a.find(selected)
		if st == nil || st.Status != core.StoryBlocked {
			return a.say("Select a blocked story to unblock it.")
		}
		var cmd tea.Cmd
		a.form, cmd = newForm("Unblock "+oneLine(st.Title), "Say what changed. Any agent can then claim the story.",
			func(_ []string, reason string) tea.Cmd {
				return a.do("Unblocked", func() error {
					// The reason has to reach whoever claims the story next.
					if err := a.Store.AddNote(a.ctx, core.User, 0, st.ID, reason); err != nil {
						return err
					}
					_, err := a.Store.ReleaseStory(a.ctx, core.User, st.ID, reason)
					return err
				})
			}).open()
		return cmd
	case "f":
		p.filter = (p.filter + 1) % len(planFilters)
		l.cursor = 0
	case "enter", "space":
		p.open[selected] = !a.isOpen(selected)
	case "right", "l":
		if l.cursor < len(l.rows) && l.rows[l.cursor].branch {
			p.open[selected] = true
		}
	case "left", "h":
		if l.cursor >= len(l.rows) {
			break
		}
		r := l.rows[l.cursor]
		if r.branch && a.isOpen(selected) {
			p.open[selected] = false
			break
		}
		for i := l.cursor; i >= 0; i-- { // already closed: go to the parent
			if l.rows[i].depth < r.depth {
				l.cursor, l.scroll = i, 0
				break
			}
		}
	case "E", "C":
		// Closing everything would hide the selection, so end up on its plan.
		for i := l.cursor; key == "C" && i >= 0 && i < len(l.rows); i-- {
			if l.rows[i].depth == 0 {
				l.cursor = i
				break
			}
		}
		for _, plan := range a.data.plans {
			p.open[makeKey(planKey, plan.ID)] = key == "E"
			for _, w := range plan.Waves {
				p.open[makeKey(waveKey, w.ID)] = key == "E"
				for _, st := range w.Stories {
					p.open[makeKey(storyKey, st.ID)] = key == "E"
				}
			}
		}
	}
	return nil
}

// find returns the plan a row belongs to, and the story if it is within one.
func (a *app) find(key string) (*core.Plan, *core.Story) {
	kind, id := parseKey(key)
	for _, plan := range a.data.plans {
		if kind == planKey && plan.ID == id {
			return plan, nil
		}
		for _, w := range plan.Waves {
			if kind == waveKey && w.ID == id {
				return plan, nil
			}
			for _, st := range w.Stories {
				if kind == storyKey && st.ID == id {
					return plan, st
				}
				for _, t := range st.Tasks {
					if kind == taskKey && t.ID == id {
						return plan, st
					}
				}
			}
		}
	}
	return nil, nil
}

func (p *plans) detail(a *app, key string, d *doc) {
	kind, id := parseKey(key)
	for _, plan := range a.data.plans {
		if kind == planKey && plan.ID == id {
			p.planDetail(a, plan, d)
			return
		}
		for _, w := range plan.Waves {
			if kind == waveKey && w.ID == id {
				p.waveDetail(plan, w, d)
				return
			}
			for _, st := range w.Stories {
				if kind == storyKey && st.ID == id {
					p.storyDetail(a, st, d)
					return
				}
				for _, t := range st.Tasks {
					if kind == taskKey && t.ID == id {
						p.taskDetail(st, t, d)
						return
					}
				}
			}
		}
	}
}

func (p *plans) planDetail(a *app, plan *core.Plan, d *doc) {
	closed, total := plan.Progress()
	d.text(bold, plan.Title)
	d.raw(statusText(plan.Status) + dim.Render(fmt.Sprintf("  plan %d  %s", plan.ID, oneLine(plan.Kind))))
	d.raw(bar(closed, total, min(30, d.width/2)) + fmt.Sprintf(" %d of %d stories", closed, total))
	d.section("Goal", plan.Goal)
	d.section("Context", plan.Context)
	d.heading("Waves")
	for _, w := range plan.Waves {
		closed, total := w.Progress()
		d.item(glyph(plan.State(w))+" ", plain, fmt.Sprintf("%d. %s (%d/%d)", w.Position, w.Title, closed, total))
	}
	d.text(dim, fmt.Sprintf("\nPlanned by %s, %s", plan.CreatedBy, ago(plan.CreatedAt, a.now)))
	p.activity(a, makeKey(planKey, plan.ID), d)
}

func (p *plans) waveDetail(plan *core.Plan, w *core.Wave, d *doc) {
	d.text(bold, w.Title)
	d.raw(statusText(plan.State(w)) + dim.Render(fmt.Sprintf("  wave %d of %d", w.Position, len(plan.Waves))))
	if plan.State(w) == core.WaveLocked {
		d.text(dim, "Opens when the waves before it are finished.")
	}
	d.section("Goal", w.Goal)
	d.heading("Stories")
	for _, st := range w.Stories {
		d.item(glyph(st.Status)+" ", plain, st.Title)
		d.item("  ", dim, st.Goal)
	}
}

func (p *plans) storyDetail(a *app, st *core.Story, d *doc) {
	d.text(bold, st.Title)
	by := ""
	if st.Assignee != "" {
		by = "  " + oneLine(st.Assignee)
	}
	d.raw(statusText(st.Status) + dim.Render(fmt.Sprintf("  story %d%s", st.ID, by)))
	if st.BlockedReason != "" {
		d.heading("Blocked")
		d.text(red, st.BlockedReason)
	}
	d.section("Goal", st.Goal)
	d.section("Result", st.Summary)
	checks := func(title string, list []*core.Check) {
		d.heading(title)
		for _, c := range list {
			d.item(glyph(c.Status)+" ", plain, c.Text)
			if c.Evidence != "" {
				d.item("  ", dim, c.Evidence)
			}
		}
	}
	checks("Acceptance criteria", st.Acceptance)
	checks("Post-success checks", st.PostSuccess)
	if len(st.Tasks) > 0 {
		d.heading("Tasks")
		for _, t := range st.Tasks {
			d.item(glyph(t.Status)+" ", plain, t.Title)
		}
	}
	d.section("Details", st.Details)
	p.activity(a, makeKey(storyKey, st.ID), d)
}

func (p *plans) taskDetail(st *core.Story, t *core.Task, d *doc) {
	d.text(bold, t.Title)
	d.raw(statusText(t.Status) + dim.Render(fmt.Sprintf("  task %d", t.ID)))
	d.section("Details", t.Details)
	d.section("Note", t.Note)
	d.section("Part of", st.Title)
}

// activity adds the history, once the history of this row has been loaded.
func (p *plans) activity(a *app, key string, d *doc) {
	if a.data.about != key || len(a.data.activity) == 0 {
		return
	}
	d.heading("Activity")
	for _, e := range a.data.activity {
		style := plain
		if e.Kind != "note" {
			style = dim
		}
		d.item(cyan.Render(oneLine(e.Actor))+" ", style, e.Text+" · "+ago(e.At, a.now))
	}
}
