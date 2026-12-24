package tui

import (
	"fmt"
	"maps"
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

	// Rows inside a revision add a path to its key: "r7/critique", "r7/0" for
	// its first wave and "r7/0/2" for the third story of that.
	revisionKey = 'r'
)

func makeKey(kind byte, id int64) string { return fmt.Sprintf("%c%d", kind, id) }

func parseKey(key string) (kind byte, id int64) {
	if key == "" {
		return 0, 0
	}
	number, _, _ := strings.Cut(key[1:], "/")
	id, _ = strconv.ParseInt(number, 10, 64)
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
	return "s start  o window  a activate  p pause  u unblock  f show: " + planFilters[p.filter].name
}

func (p *plans) empty(a *app) string {
	if len(a.data.plans) > 0 {
		return fmt.Sprintf("No %s plans. Press f to see others.", planFilters[p.filter].name)
	}
	return "No plans yet.\n\nPlans are written by agents. Connect an agent to http://" +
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
			mark: glyph(plan.Status), title: bold.Render(oneLine(plan.Title)),
			facts: dots(state(plan.Status), bar(closed, total, 8), progress(closed, total), oneLine(plan.Kind), review(plan))})
		if !a.isOpen(key) {
			continue
		}
		reviewing := plan.Status == core.PlanDraft || plan.UnderReview()
		if reviewing {
			rows = append(rows, revisionRows(a, plan)...)
		}
		for _, w := range plan.Waves {
			closed, total := w.Progress()
			key, style := makeKey(waveKey, w.ID), plain
			if plan.State(w) == core.WaveLocked {
				style = dim
			}
			rows = append(rows, row{key: key, depth: 1, branch: true,
				mark: glyph(plan.State(w)), title: style.Render(fmt.Sprintf("%d. %s", w.Position, oneLine(w.Title))),
				facts: dots(state(plan.State(w)), progress(closed, total))})
			if !a.isOpen(key) {
				continue
			}
			for _, st := range w.Stories {
				key := makeKey(storyKey, st.ID)
				rows = append(rows, row{key: key, depth: 2, branch: len(st.Tasks) > 0,
					mark: glyph(st.Status), title: style.Render(oneLine(st.Title)),
					facts: dots(state(st.Status), oneLine(st.Assignee), a.windowFact(st), tasksDone(st), oneLine(st.BlockedReason))})
				if !a.isOpen(key) {
					continue
				}
				for _, t := range st.Tasks {
					rows = append(rows, row{key: makeKey(taskKey, t.ID), depth: 3,
						mark: glyph(t.Status), title: style.Render(oneLine(t.Title)),
						facts: dots(state(t.Status), oneLine(t.Note))})
				}
			}
		}
		if !reviewing { // only history now, so after the work
			rows = append(rows, revisionRows(a, plan)...)
		}
	}
	return rows
}

// revisionRows lists the revisions of a plan. An open one shows its critique,
// waves and stories.
func revisionRows(a *app, plan *core.Plan) []row {
	var rows []row
	for _, r := range plan.Revisions {
		key := makeKey(revisionKey, r.ID)
		rows = append(rows, row{key: key, depth: 1, branch: r.Changes,
			mark: revisionMark(r), title: fmt.Sprintf("Revision %d", r.Number),
			facts: dots(revisionKind(r), oneLine(r.Author), oneLine(r.Summary))})
		n := a.data.contents[r.ID]
		if n == nil || !a.isOpen(key) {
			continue
		}
		rows = append(rows, row{key: key + "/critique", depth: 2, mark: cyan.Render("✎"),
			title: "Critique and changes", facts: dots(oneLine(r.Summary))})
		for i, w := range n.Waves {
			key := fmt.Sprintf("%s/%d", key, i)
			rows = append(rows, row{key: key, depth: 2, branch: true, mark: dim.Render("○"),
				title: fmt.Sprintf("%d. %s", i+1, oneLine(w.Title)), facts: dots(count(len(w.Stories), "story"))})
			if !a.isOpen(key) {
				continue
			}
			for j, st := range w.Stories {
				rows = append(rows, row{key: fmt.Sprintf("%s/%d", key, j), depth: 3, mark: dim.Render("○"),
					title: oneLine(st.Title), facts: dots(revisedTasks(&st), oneLine(st.Goal))})
			}
		}
	}
	return rows
}

// revisionPart returns the wave or the story of n that the key of a row names,
// if it names one.
func revisionPart(n *core.NewPlan, key string) (*core.NewWave, *core.NewStory) {
	path := strings.Split(key, "/")[1:]
	if n == nil || len(path) == 0 {
		return nil, nil
	}
	i, err := strconv.Atoi(path[0])
	if err != nil || i >= len(n.Waves) {
		return nil, nil
	}
	w := &n.Waves[i]
	if len(path) == 1 {
		return w, nil
	}
	j, err := strconv.Atoi(path[1])
	if err != nil || j >= len(w.Stories) {
		return w, nil
	}
	return w, &w.Stories[j]
}

// review says where the review of a plan stands, if there was one.
func review(plan *core.Plan) string {
	switch {
	case plan.UnderReview():
		return yellow.Render("under review") + dot + count(len(plan.Revisions), "revision")
	case plan.Final() != nil:
		return "final"
	}
	return ""
}

func revisionMark(r *core.Revision) string {
	if r.Final {
		return glyph(core.StoryDone)
	}
	return cyan.Render("✎")
}

func revisionKind(r *core.Revision) string {
	switch {
	case r.Final:
		return "final"
	case !r.Changes:
		return "critique only"
	}
	return ""
}

// findRevision returns a revision and its plan.
func findRevision(plans []*core.Plan, id int64) (*core.Plan, *core.Revision) {
	for _, plan := range plans {
		for _, r := range plan.Revisions {
			if r.ID == id {
				return plan, r
			}
		}
	}
	return nil, nil
}

// finalForm asks to make a revision final.
func (a *app) finalForm(id int64) tea.Cmd {
	plan, r := findRevision(a.data.plans, id)
	switch {
	case plan == nil:
		return nil
	case plan.Final() != nil:
		return a.say("This plan is final already. Select the plan itself to activate it.")
	case !r.Changes:
		return a.say("This revision is only a critique, without a plan to adopt.")
	}
	latest := len(plan.Revisions)
	var cmd tea.Cmd
	a.form, cmd = newForm(fmt.Sprintf("Make revision %d of %s final", r.Number, oneLine(plan.Title)),
		"It replaces the draft, and the plan takes no more revisions. You can add why.",
		func(_ []string, why string) tea.Cmd {
			return a.do(fmt.Sprintf("Revision %d is now the final plan. Press a on the plan to activate it.", r.Number), func() error {
				_, err := a.Store.FinalizePlan(a.ctx, core.User, plan.ID, core.FinalRevision{Latest: latest, Adopt: r.Number, Summary: why})
				return err
			})
		}).open()
	return cmd
}

// progress counts the closed stories.
func progress(closed, total int) string {
	return fmt.Sprintf("%d of %s", closed, count(total, "story"))
}

// tasksDone counts the tasks that need no more work.
func tasksDone(st *core.Story) string {
	if len(st.Tasks) == 0 {
		return ""
	}
	closed := 0
	for _, t := range st.Tasks {
		if t.Status == core.TaskDone || t.Status == core.TaskSkipped {
			closed++
		}
	}
	return fmt.Sprintf("%d of %s", closed, count(len(st.Tasks), "task"))
}

func (p *plans) key(a *app, key, selected string) tea.Cmd {
	l := &a.lists[a.tab]
	if kind, id := parseKey(selected); kind == revisionKey && key == "a" {
		return a.finalForm(id)
	}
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
	case "s":
		return a.startForm(selected)
	case "o":
		return a.showWindow(selected)
	case "f":
		p.filter = (p.filter + 1) % len(planFilters)
		l.cursor = 0
	case "enter", "space":
		if l.cursor < len(l.rows) && !l.rows[l.cursor].branch { // nothing to open but its details
			a.dialog, l.scroll = true, 0
			break
		}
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
		// "E" leaves revisions closed: each holds a whole plan.
		maps.DeleteFunc(p.open, func(key string, _ bool) bool { return key != "" && key[0] == revisionKey })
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
		for _, r := range plan.Revisions {
			if kind == revisionKey && r.ID == id {
				return plan, nil
			}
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
	if kind == revisionKey {
		if plan, r := findRevision(a.data.plans, id); plan != nil {
			p.revisionDetail(a, plan, r, key, d)
		}
		return
	}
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
	d.facts(glyph(plan.Status)+" "+state(plan.Status), fmt.Sprintf("plan %d", plan.ID), oneLine(plan.Kind), review(plan), oneLine(plan.Folder))
	d.facts(bar(closed, total, min(30, d.width/2)), progress(closed, total))
	d.section("Goal", plan.Goal)
	d.section("Context", plan.Context)
	d.heading("Waves")
	for _, w := range plan.Waves {
		closed, total := w.Progress()
		d.entry(glyph(plan.State(w)), fmt.Sprintf("%d. %s", w.Position, w.Title), word(plan.State(w)), progress(closed, total))
	}
	if len(plan.Revisions) > 0 {
		d.heading("Revisions")
		for _, r := range plan.Revisions {
			d.entry(revisionMark(r), fmt.Sprintf("Revision %d", r.Number), revisionKind(r), r.Author, ago(r.CreatedAt, a.now), r.Summary)
		}
	}
	d.text(dim, fmt.Sprintf("\nPlanned by %s · %s", plan.CreatedBy, ago(plan.CreatedAt, a.now)))
	p.activity(a, makeKey(planKey, plan.ID), d)
}

// revisionDetail describes a revision, or the wave or story of it that key names.
func (p *plans) revisionDetail(a *app, plan *core.Plan, r *core.Revision, key string, d *doc) {
	n := a.data.contents[r.ID] // nil for only a critique, or when not loaded yet
	wave, story := revisionPart(n, key)
	switch {
	case story != nil:
		revisedStory(r, story, d)
	case wave != nil:
		revisedWave(r, wave, d)
	default:
		d.text(bold, fmt.Sprintf("Revision %d of %s", r.Number, plan.Title))
		d.facts(revisionKind(r), oneLine(r.Author), ago(r.CreatedAt, a.now))
		if plan.UnderReview() && r.Changes {
			d.text(dim, "Press a to make it the final plan.")
		}
		d.section("Critique and changes", r.Summary)
		if n == nil {
			return
		}
		d.section("Title", n.Title)
		d.section("Goal", n.Goal)
		d.section("Context", n.Context)
		for i, w := range n.Waves {
			d.heading(oneLine(fmt.Sprintf("Wave %d. %s", i+1, w.Title)))
			for _, st := range w.Stories {
				d.item("○ ", plain, st.Title)
				d.item("  ", dim, st.Goal)
			}
		}
	}
}

func revisedWave(r *core.Revision, w *core.NewWave, d *doc) {
	d.text(bold, w.Title)
	d.facts(fmt.Sprintf("wave in revision %d", r.Number), count(len(w.Stories), "story"))
	d.section("Goal", w.Goal)
	d.heading("Stories")
	for _, st := range w.Stories {
		d.entry("○", st.Title, revisedTasks(&st))
		d.item("  ", dim, st.Goal)
	}
}

func revisedStory(r *core.Revision, st *core.NewStory, d *doc) {
	d.text(bold, st.Title)
	d.facts(fmt.Sprintf("story in revision %d", r.Number), revisedTasks(st))
	d.section("Goal", st.Goal)
	list := func(title string, items []string) {
		d.heading(title)
		for _, s := range items {
			d.entry("○", s)
		}
	}
	list("Acceptance criteria", st.Acceptance)
	list("Post-success checks", st.PostSuccess)
	if len(st.Tasks) > 0 {
		d.heading("Tasks")
		for _, t := range st.Tasks {
			d.entry("○", t.Title)
			if t.Details != "" {
				d.item("  ", dim, t.Details)
			}
		}
	}
	d.section("Details", st.Details)
}

func revisedTasks(st *core.NewStory) string {
	if len(st.Tasks) == 0 {
		return ""
	}
	return count(len(st.Tasks), "task")
}

func (p *plans) waveDetail(plan *core.Plan, w *core.Wave, d *doc) {
	d.text(bold, w.Title)
	closed, total := w.Progress()
	d.facts(glyph(plan.State(w))+" "+state(plan.State(w)), fmt.Sprintf("wave %d of %d", w.Position, len(plan.Waves)), progress(closed, total))
	if plan.State(w) == core.WaveLocked {
		d.text(dim, "Opens when the waves before it are finished.")
	}
	d.section("Goal", w.Goal)
	d.heading("Stories")
	for _, st := range w.Stories {
		d.entry(glyph(st.Status), st.Title, word(st.Status), st.Assignee, tasksDone(st))
		d.item("  ", dim, st.Goal)
	}
}

func (p *plans) storyDetail(a *app, st *core.Story, d *doc) {
	d.text(bold, st.Title)
	d.facts(glyph(st.Status)+" "+state(st.Status), fmt.Sprintf("story %d", st.ID), oneLine(st.Assignee), a.windowFact(st), tasksDone(st))
	if st.BlockedReason != "" {
		d.heading("Blocked")
		d.text(red, st.BlockedReason)
	}
	d.section("Goal", st.Goal)
	d.section("Result", st.Summary)
	checks := func(title string, list []*core.Check) {
		d.heading(title)
		for _, c := range list {
			d.entry(glyph(c.Status), c.Text, word(c.Status), c.Evidence)
		}
	}
	checks("Acceptance criteria", st.Acceptance)
	checks("Post-success checks", st.PostSuccess)
	if len(st.Tasks) > 0 {
		d.heading("Tasks")
		for _, t := range st.Tasks {
			d.entry(glyph(t.Status), t.Title, word(t.Status), t.Note)
		}
	}
	d.section("Details", st.Details)
	p.activity(a, makeKey(storyKey, st.ID), d)
}

func (p *plans) taskDetail(st *core.Story, t *core.Task, d *doc) {
	d.text(bold, t.Title)
	d.facts(glyph(t.Status)+" "+state(t.Status), fmt.Sprintf("task %d", t.ID))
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
		mark := dim.Render("·")
		if e.Kind == "note" {
			mark = cyan.Render("✎")
		}
		d.entry(mark, e.Text, oneLine(e.Actor)+dot+ago(e.At, a.now))
	}
}
