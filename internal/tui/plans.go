package tui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

// Row keys are a letter for the kind followed by the ID.
const (
	groupKey = 'g' // by its index in planGroups
	planKey  = 'p'
	waveKey  = 'w'
	storyKey = 's'
	taskKey  = 't'
	humanKey = 'h' // with a path for its parts and steps: "h7/setup/0"

	linkKey = 'l'
	// linksKey is the row that holds the repository and links of a plan, by its
	// ID.
	linksKey = 'L'
	// revisionsKey is the row that holds all revisions of a plan, by its ID.
	revisionsKey = 'R'
	// Rows inside a revision add a path to its key: "r7/critique", "r7/0" for
	// its first wave, "r7/0/2" for the third story of that and "r7/0/human/1"
	// for its second human check.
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

// planGroups are the trees at the top level. Each holds the plans with certain
// statuses, and only shows when there are any.
var planGroups = []planGroup{
	{"Drafts", "Plans to review before anyone can work on them.", []string{core.PlanDraft}, true},
	{"Open", "Plans that agents can work on.", []string{core.PlanActive}, true},
	{"Paused", "Plans that nobody can start new work on for now.", []string{core.PlanPaused}, false},
	{"Closed", "Plans that are done or archived.", []string{core.PlanDone, core.PlanArchived}, false},
}

type planGroup struct {
	name     string
	about    string
	statuses []string
	open     bool // unless the user closes it
}

// closedGroup is the index of the group for plans that need no more work.
const closedGroup = 3

// grouped returns the plans in the group with this index.
func (a *app) grouped(group int) []*core.Plan {
	var plans []*core.Plan
	for _, plan := range a.data.plans {
		if slices.Contains(planGroups[group].statuses, plan.Status) {
			plans = append(plans, plan)
		}
	}
	return plans
}

// plans is the tree of plan, wave, story and task.
type plans struct {
	// only is the name of the one group to show, or "" for all.
	only string
	// open holds what the user opened or closed. Anything else has its default:
	// active plans and some groups are open, and the rest is closed.
	open map[string]bool
}

func newPlans() *plans { return &plans{open: map[string]bool{}} }

func (p *plans) name() string { return "Plans" }
func (p *plans) hints(a *app) string {
	window := ""
	if _, st := a.find(a.lists[a.tab].selected()); st != nil && a.window(st.ID) != nil {
		window = "o window  "
	}
	return "s start  " + window + "f filter: " + strings.ToLower(cmp.Or(p.only, "all"))
}

func (p *plans) empty(a *app) string {
	if len(a.data.plans) > 0 {
		return "No plans here any more. Press f to see the others."
	}
	return "No plans yet.\n\nPlans are written by agents. Connect an agent to http://" +
		a.Addr + "/mcp and ask it to plan something. It will appear here."
}

func (a *app) isOpen(key string) bool {
	p := a.screens[0].(*plans)
	if open, ok := p.open[key]; ok {
		return open
	}
	if isPart(key) {
		return true // opening a human check shows all of its steps
	}
	kind, id := parseKey(key)
	if kind == groupKey {
		return planGroups[id].open
	}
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
	for i, group := range planGroups {
		plans := a.grouped(i)
		if p.only == group.name {
			return planRows(a, plans)
		}
		if len(plans) == 0 || p.only != "" {
			continue
		}
		key := makeKey(groupKey, int64(i))
		r := row{key: key, branch: true, mark: cyan.Render(middleDot), title: bold.Render(group.name),
			facts: dots(count(len(plans), "plan"))}
		if a.isOpen(key) {
			rows = append(rows, r)
			for _, r := range planRows(a, plans) {
				r.depth++ // below the group
				rows = append(rows, r)
			}
			continue
		}
		// Say what the rows under it would.
		needs := 0
		for _, plan := range plans {
			needs += plan.NeedsPerson()
		}
		r.facts = dots(r.facts, needsYou(needs))
		if a.Animate && slices.ContainsFunc(plans, a.workingIn) {
			r.mark = cyan.Render(a.spinner())
		}
		rows = append(rows, r)
	}
	return rows
}

// filter shows the next group that has plans, or all of them after the last.
func (p *plans) filter(a *app) {
	next := 1 + slices.IndexFunc(planGroups, func(g planGroup) bool { return g.name == p.only })
	p.only = ""
	for i := next; i < len(planGroups); i++ {
		if len(a.grouped(i)) > 0 {
			p.only = planGroups[i].name
			return
		}
	}
}

// planRows shows plans and what is open in them.
func planRows(a *app, plans []*core.Plan) []row {
	var rows []row
	for _, plan := range plans {
		closed, total := plan.Progress()
		key := makeKey(planKey, plan.ID)
		mark := glyph(plan.Status)
		if !a.isOpen(key) { // otherwise the rows under it move
			mark = a.planMark(plan)
		}
		rows = append(rows, row{key: key, branch: true,
			mark: mark, title: dim.Render(plan.Code) + " " + bold.Render(oneLine(plan.Title)),
			facts: dots(state(plan.Status), bar(closed, total, 8), progress(closed, total), oneLine(plan.Kind), review(plan), needsYou(plan.NeedsPerson()))})
		if !a.isOpen(key) {
			continue
		}
		rows = append(rows, revisionRows(a, plan)...)
		rows = append(rows, planLinkRows(a, plan)...)
		for _, w := range plan.Waves {
			closed, total := w.Progress()
			key, style := makeKey(waveKey, w.ID), plain
			needs := ""
			if plan.State(w) != core.WaveValidating { // which says so itself
				needs = needsYou(plan.NeedsPersonIn(w))
			}
			if plan.State(w) == core.WaveLocked {
				style = dim
			}
			mark := glyph(plan.State(w))
			if !a.isOpen(key) {
				mark = a.waveMark(plan, w)
			}
			rows = append(rows, row{key: key, depth: 1, branch: true,
				mark: mark, title: style.Render(fmt.Sprintf("%d. %s", w.Position, oneLine(w.Title))),
				facts: dots(state(plan.State(w)), progress(closed, total), needs)})
			if !a.isOpen(key) {
				continue
			}
			for _, st := range w.Stories {
				key := makeKey(storyKey, st.ID)
				rows = append(rows, row{key: key, depth: 2, branch: len(st.Tasks)+len(st.Links) > 0,
					mark: a.storyMark(st), title: dim.Render(st.Code) + " " + style.Render(oneLine(st.Title)),
					facts: dots(state(st.Status), oneLine(holder(st)), a.windowFact(st), agentGone(st), tasksDone(st), linked(st.Links), oneLine(st.BlockedReason))})
				if !a.isOpen(key) {
					continue
				}
				for _, t := range st.Tasks {
					rows = append(rows, row{key: makeKey(taskKey, t.ID), depth: 3,
						mark: a.taskMark(st, t), title: style.Render(oneLine(t.Title)),
						facts: dots(state(t.Status), oneLine(t.Note))})
				}
				for _, l := range st.Links {
					rows = append(rows, linkRow(l, 3))
				}
			}
			for _, c := range w.HumanChecks {
				key := makeKey(humanKey, c.ID)
				rows = append(rows, row{key: key, depth: 2, branch: true,
					mark: glyph(c.Status), title: style.Render(oneLine(c.Title)),
					facts: dots("human check", word(c.Status), oneLine(c.Note))})
				rows = append(rows, a.stepRows(key, 3, &c.NewHumanCheck)...)
			}
		}
	}
	return rows
}

// revisionRows puts the revisions of a plan under one row. An open revision
// shows its critique, waves and stories.
func revisionRows(a *app, plan *core.Plan) []row {
	if len(plan.Revisions) == 0 {
		return nil
	}
	final := ""
	if r := plan.Final(); r != nil {
		final = fmt.Sprintf("revision %d is final", r.Number)
	}
	group := makeKey(revisionsKey, plan.ID)
	rows := []row{{key: group, depth: 1, branch: true, mark: cyan.Render(middleDot), title: "Revisions",
		facts: dots(count(len(plan.Revisions), "revision"), final)}}
	if !a.isOpen(group) {
		return rows
	}
	for _, r := range plan.Revisions {
		key := makeKey(revisionKey, r.ID)
		rows = append(rows, row{key: key, depth: 2, branch: r.Changes,
			mark: revisionMark(r), title: fmt.Sprintf("Revision %d", r.Number),
			facts: dots(revisionKind(r), oneLine(r.By()), oneLine(r.Summary))})
		n := a.data.contents[r.ID]
		if n == nil || !a.isOpen(key) {
			continue
		}
		rows = append(rows, row{key: key + "/critique", depth: 3, mark: cyan.Render(middleDot),
			title: "Critique and changes", facts: dots(oneLine(r.Summary))})
		for i, w := range n.Waves {
			key := fmt.Sprintf("%s/%d", key, i)
			rows = append(rows, row{key: key, depth: 3, branch: true, mark: dim.Render(circle),
				title: fmt.Sprintf("%d. %s", i+1, oneLine(w.Title)), facts: dots(count(len(w.Stories), "story"))})
			if !a.isOpen(key) {
				continue
			}
			for j, st := range w.Stories {
				rows = append(rows, row{key: fmt.Sprintf("%s/%d", key, j), depth: 4, mark: dim.Render(circle),
					title: oneLine(st.Title), facts: dots(revisedTasks(&st), oneLine(st.Goal))})
			}
			for j, c := range w.HumanChecks {
				key := fmt.Sprintf("%s/human/%d", key, j)
				rows = append(rows, row{key: key, depth: 4, branch: true, mark: dim.Render(circle),
					title: oneLine(c.Title), facts: dots("human check")})
				rows = append(rows, a.stepRows(key, 5, &c)...)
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

// checkPart is one list of steps in a human check.
type checkPart struct {
	key   string
	title string
	steps []string
}

// checkParts returns the parts of a check that have steps.
func checkParts(c *core.NewHumanCheck) []checkPart {
	return slices.DeleteFunc([]checkPart{
		{"setup", "Set up", c.Setup},
		{"validate", "Validate", c.Steps},
		{"confirm", "Confirm that", c.Confirm},
		{"teardown", "Tear down", c.Teardown},
	}, func(p checkPart) bool { return len(p.steps) == 0 })
}

// isPart reports whether a key names a part of a human check.
func isPart(key string) bool {
	switch key[strings.LastIndex(key, "/")+1:] {
	case "setup", "validate", "confirm", "teardown":
		return true
	}
	return false
}

// stepRows shows the parts and steps of the human check with this key, if it
// is open.
func (a *app) stepRows(key string, depth int, c *core.NewHumanCheck) []row {
	if !a.isOpen(key) {
		return nil
	}
	var rows []row
	for _, part := range checkParts(c) {
		key := key + "/" + part.key
		rows = append(rows, row{key: key, depth: depth, branch: true, mark: cyan.Render(middleDot),
			title: part.title, facts: dots(count(len(part.steps), "step"))})
		if !a.isOpen(key) {
			continue
		}
		for i, s := range part.steps {
			rows = append(rows, row{key: fmt.Sprintf("%s/%d", key, i), depth: depth + 1,
				mark: dim.Render(middleDot), title: fmt.Sprintf("%d. %s", i+1, oneLine(s))})
		}
	}
	return rows
}

// needsYou marks a row with how many things in it wait for the user.
func needsYou(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return yellow.Render("needs you")
	}
	return yellow.Render(fmt.Sprintf("needs you (%d)", n))
}

// waiting counts what waits for the user in all plans.
func (a *app) waiting() (n int) {
	for _, plan := range a.data.plans {
		n += plan.NeedsPerson()
	}
	return n
}

// agentGone says that the agent on a story was lost.
func agentGone(st *core.Story) string {
	if !st.AgentGone {
		return ""
	}
	return yellow.Render("agent gone")
}

// findHumanCheck returns a human check with the plan and wave it is in.
func (a *app) findHumanCheck(id int64) (*core.Plan, *core.Wave, *core.HumanCheck) {
	for _, plan := range a.data.plans {
		for _, w := range plan.Waves {
			for _, c := range w.HumanChecks {
				if c.ID == id {
					return plan, w, c
				}
			}
		}
	}
	return nil, nil, nil
}

// checkForm asks for the result of a human check.
func (a *app) checkForm(selected string) tea.Cmd {
	kind, id := parseKey(selected)
	plan, w, c := a.findHumanCheck(id)
	if kind != humanKey || c == nil {
		return a.say("Open a wave and select one of its human checks to record the result.")
	}
	if plan.State(w) != core.WaveValidating {
		return a.do("", func() error { // says why not
			_, err := a.Store.RecordHumanCheck(a.ctx, id, true, "")
			return err
		})
	}
	var cmd tea.Cmd
	a.form, cmd = newForm("Check: "+oneLine(c.Title), "Up and down choose the result. Say what you saw; agents get it when the check failed.",
		func(fields []string, note string) tea.Cmd {
			result := strings.TrimSpace(fields[0])
			return a.do("Recorded: "+result, func() error {
				if result != core.CheckPassed && result != core.CheckFailed {
					return fmt.Errorf("the result is passed or failed, not %q", result)
				}
				_, err := a.Store.RecordHumanCheck(a.ctx, id, result == core.CheckPassed, note)
				return err
			})
		}).choice("Result", core.CheckPassed, []string{core.CheckPassed, core.CheckFailed}).openAt(0)
	a.form.body.Placeholder = "What you saw"
	return cmd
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
	return cyan.Render(middleDot)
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
		return a.say("This plan is final already. Ask an agent to activate it.")
	case !r.Changes:
		return a.say("This revision is only a critique, without a plan to adopt.")
	}
	latest := len(plan.Revisions)
	var cmd tea.Cmd
	a.form, cmd = newForm(fmt.Sprintf("Make revision %d of %s final", r.Number, planName(plan)),
		"It replaces the draft, and the plan takes no more revisions. You can add why.",
		func(_ []string, why string) tea.Cmd {
			return a.do(fmt.Sprintf("Revision %d is now the final plan. Ask an agent to activate it.", r.Number), func() error {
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

// planName is what people call a plan: its code and its title.
func planName(p *core.Plan) string { return p.Code + " " + oneLine(p.Title) }

// storyName is what people call a story: its code and its title.
func storyName(st *core.Story) string { return st.Code + " " + oneLine(st.Title) }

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
	case "v":
		return a.checkForm(selected)
	case "L":
		return a.linkForm(selected)
	case "R":
		return a.repositoryForm(selected)
	case "x":
		return a.removeLink(selected)
	case "s":
		return a.startForm(selected)
	case "o":
		return a.showWindow(selected)
	case "f":
		p.filter(a)
		// Keep the selection if it is still in view, or else start at the top.
		if !slices.ContainsFunc(p.rows(a), func(r row) bool { return r.key == selected }) {
			l.rows, l.cursor = nil, 0
		}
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
		// Closing the plans would hide the selection, so end up on its plan.
		for i := l.cursor; key == "C" && i >= 0 && i < len(l.rows); i-- {
			if l.rows[i].key[0] == planKey || l.rows[i].depth == 0 {
				l.cursor = i
				break
			}
		}
		// "E" leaves revisions closed: each holds a whole plan.
		maps.DeleteFunc(p.open, func(key string, _ bool) bool {
			kind, _ := parseKey(key)
			return kind == revisionKey || kind == revisionsKey || kind == humanKey
		})
		var inView []*core.Plan
		// Only plans in view change. "E" also opens the groups with work left.
		for i, group := range planGroups {
			shown := group.name == p.only || p.only == "" && (i != closedGroup || a.isOpen(makeKey(groupKey, int64(i))))
			if key == "E" && p.only == "" && shown {
				p.open[makeKey(groupKey, int64(i))] = true
			}
			if shown {
				inView = append(inView, a.grouped(i)...)
			}
		}
		for _, plan := range inView {
			p.open[makeKey(planKey, plan.ID)] = key == "E"
			p.open[makeKey(linksKey, plan.ID)] = key == "E"
			for _, w := range plan.Waves {
				p.open[makeKey(waveKey, w.ID)] = key == "E"
				for _, c := range w.HumanChecks {
					p.open[makeKey(humanKey, c.ID)] = key == "E"
				}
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
	if kind == linkKey {
		plan, st, _ := a.findLink(id)
		return plan, st
	}
	for _, plan := range a.data.plans {
		if (kind == planKey || kind == linksKey) && plan.ID == id {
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
			for _, c := range w.HumanChecks {
				if kind == humanKey && c.ID == id {
					return plan, nil
				}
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
	if kind == groupKey {
		d.text(bold, planGroups[id].name)
		d.text(dim, planGroups[id].about)
		d.heading("Plans")
		for _, plan := range a.grouped(int(id)) {
			closed, total := plan.Progress()
			d.entry(a.planMark(plan), planName(plan), word(plan.Status), progress(closed, total))
		}
		return
	}
	if kind == revisionKey {
		if plan, r := findRevision(a.data.plans, id); plan != nil {
			p.revisionDetail(a, plan, r, key, d)
		}
		return
	}
	if kind == humanKey {
		if plan, w, c := a.findHumanCheck(id); c != nil {
			humanDetail(a, plan, w, c, d)
		}
		return
	}
	if kind == linkKey {
		if _, st, l := a.findLink(id); l != nil {
			linkDetail(a, st, l, d)
		}
		return
	}
	for _, plan := range a.data.plans {
		if kind == linksKey && plan.ID == id {
			d.text(bold, plan.Title)
			listLinks(plan.Repository, plan.Links, d)
			return
		}
		if kind == planKey && plan.ID == id {
			p.planDetail(a, plan, d)
			return
		}
		if kind == revisionsKey && plan.ID == id {
			d.text(bold, plan.Title)
			listRevisions(a, plan, d)
			return
		}
		for _, w := range plan.Waves {
			if kind == waveKey && w.ID == id {
				p.waveDetail(a, plan, w, d)
				return
			}
			for _, st := range w.Stories {
				if kind == storyKey && st.ID == id {
					p.storyDetail(a, st, d)
					return
				}
				for _, t := range st.Tasks {
					if kind == taskKey && t.ID == id {
						p.taskDetail(a, st, t, d)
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
	d.facts(a.planMark(plan)+" "+state(plan.Status), plan.Code, fmt.Sprintf("plan %d", plan.ID), oneLine(plan.Kind), review(plan), oneLine(plan.Folder))
	d.facts(bar(closed, total, min(30, d.width/2)), progress(closed, total))
	d.section("Goal", plan.Goal)
	d.section("Context", plan.Context)
	listLinks(plan.Repository, plan.Links, d)
	d.heading("Waves")
	for _, w := range plan.Waves {
		closed, total := w.Progress()
		d.entry(a.waveMark(plan, w), fmt.Sprintf("%d. %s", w.Position, w.Title), word(plan.State(w)), progress(closed, total))
	}
	listRevisions(a, plan, d)
	d.text(dim, fmt.Sprintf("\nPlanned by %s · %s", plan.CreatedBy, ago(plan.CreatedAt, a.now)))
	p.activity(a, makeKey(planKey, plan.ID), d)
}

func listRevisions(a *app, plan *core.Plan, d *doc) {
	if len(plan.Revisions) == 0 {
		return
	}
	d.heading("Revisions")
	for _, r := range plan.Revisions {
		d.entry(revisionMark(r), fmt.Sprintf("Revision %d", r.Number), revisionKind(r), r.By(), ago(r.CreatedAt, a.now), r.Summary)
	}
}

// revisionDetail describes a revision, or the wave or story of it that key names.
func (p *plans) revisionDetail(a *app, plan *core.Plan, r *core.Revision, key string, d *doc) {
	n := a.data.contents[r.ID] // nil for only a critique, or when not loaded yet
	wave, story := revisionPart(n, key)
	check := revisedCheck(wave, key)
	switch {
	case check != nil:
		d.text(bold, check.Title)
		d.facts(fmt.Sprintf("human check in revision %d", r.Number))
		instructions(check, d)
	case story != nil:
		revisedStory(r, story, d)
	case wave != nil:
		revisedWave(r, wave, d)
	default:
		d.text(bold, fmt.Sprintf("Revision %d of %s", r.Number, plan.Title))
		d.facts(revisionKind(r), oneLine(r.By()), ago(r.CreatedAt, a.now))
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

// revisedCheck returns the human check of w that the key names, if it does.
func revisedCheck(w *core.NewWave, key string) *core.NewHumanCheck {
	path := strings.Split(key, "/")
	if w == nil || len(path) < 4 || path[2] != "human" {
		return nil
	}
	if i, err := strconv.Atoi(path[3]); err == nil && i < len(w.HumanChecks) {
		return &w.HumanChecks[i]
	}
	return nil
}

func revisedWave(r *core.Revision, w *core.NewWave, d *doc) {
	d.text(bold, w.Title)
	d.facts(fmt.Sprintf("wave in revision %d", r.Number), count(len(w.Stories), "story"))
	d.section("Goal", w.Goal)
	d.heading("Stories")
	for _, st := range w.Stories {
		d.entry(circle, st.Title, revisedTasks(&st))
		d.item("  ", dim, st.Goal)
	}
	for _, c := range w.HumanChecks {
		d.heading("Human check: " + oneLine(c.Title))
		instructions(&c, d)
	}
}

func humanDetail(a *app, plan *core.Plan, w *core.Wave, c *core.HumanCheck, d *doc) {
	d.text(bold, c.Title)
	when := ""
	if !c.CheckedAt.IsZero() {
		when = "checked " + ago(c.CheckedAt, a.now)
	}
	d.facts(glyph(c.Status)+" "+state(c.Status), "human check", fmt.Sprintf("wave %d", w.Position), when)
	switch plan.State(w) {
	case core.WaveValidating:
		d.text(yellow, "Ready for you. Press v to record the result.")
	case core.WaveOpen, core.WaveLocked:
		d.text(dim, "You will be asked when every story in the wave is finished.")
	}
	d.section("Your note", c.Note)
	instructions(&c.NewHumanCheck, d)
}

// instructions lists the steps of a human check.
func instructions(c *core.NewHumanCheck, d *doc) {
	for _, part := range checkParts(c) {
		d.heading(part.title)
		for i, s := range part.steps {
			d.item(fmt.Sprintf("%d. ", i+1), plain, s)
		}
	}
}

func revisedStory(r *core.Revision, st *core.NewStory, d *doc) {
	d.text(bold, st.Title)
	d.facts(fmt.Sprintf("story in revision %d", r.Number), revisedTasks(st))
	d.section("Goal", st.Goal)
	list := func(title string, items []string) {
		d.heading(title)
		for _, s := range items {
			d.entry(circle, s)
		}
	}
	list("Acceptance criteria", st.Acceptance)
	list("Post-success checks", st.PostSuccess)
	if len(st.Tasks) > 0 {
		d.heading("Tasks")
		for _, t := range st.Tasks {
			d.entry(circle, t.Title)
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

func (p *plans) waveDetail(a *app, plan *core.Plan, w *core.Wave, d *doc) {
	d.text(bold, w.Title)
	closed, total := w.Progress()
	d.facts(a.waveMark(plan, w)+" "+state(plan.State(w)), fmt.Sprintf("wave %d of %d", w.Position, len(plan.Waves)), progress(closed, total))
	if plan.State(w) == core.WaveLocked {
		d.text(dim, "Opens when the waves before it are finished.")
	}
	d.section("Goal", w.Goal)
	d.heading("Stories")
	for _, st := range w.Stories {
		d.entry(a.storyMark(st), storyName(st), word(st.Status), st.Assignee, tasksDone(st))
		d.item("  ", dim, st.Goal)
	}
	if len(w.HumanChecks) > 0 {
		d.heading("Human checks")
		for _, c := range w.HumanChecks {
			d.entry(glyph(c.Status), c.Title, word(c.Status), c.Note)
		}
	}
}

func (p *plans) storyDetail(a *app, st *core.Story, d *doc) {
	d.text(bold, st.Title)
	d.facts(a.storyMark(st)+" "+state(st.Status), st.Code, fmt.Sprintf("story %d", st.ID), oneLine(st.Assignee), a.windowFact(st), agentGone(st), tasksDone(st))
	if st.BlockedReason != "" {
		d.heading("Blocked")
		d.text(red, st.BlockedReason)
		d.text(yellow, "Give an agent your answer and ask it to unblock the story.")
	}
	if st.AgentGone {
		d.text(yellow, "The window of its agent was closed before the story was finished. Press s to start another agent.")
	}
	d.section("Goal", st.Goal)
	d.section("Result", st.Summary)
	if len(st.Contributors) > 0 {
		d.heading("Worked on by")
		for _, c := range st.Contributors {
			result := ""
			if c.Completed {
				result = "handed in the result"
			}
			d.entry(cyan.Render(middleDot), c.String(), result, "last active "+ago(c.To, a.now))
		}
	}
	listLinks(core.Repository{}, st.Links, d)
	checks := func(title string, list []*core.Check) {
		d.heading(title)
		for _, c := range list {
			by := ""
			if c.CheckedBy != "" {
				by = "by " + c.CheckedBy
			}
			d.entry(glyph(c.Status), c.Text, word(c.Status), c.Evidence, by)
		}
	}
	checks("Acceptance criteria", st.Acceptance)
	checks("Post-success checks", st.PostSuccess)
	if len(st.Tasks) > 0 {
		d.heading("Tasks")
		for _, t := range st.Tasks {
			d.entry(a.taskMark(st, t), t.Title, word(t.Status), t.Note)
		}
	}
	d.section("Details", st.Details)
	p.activity(a, makeKey(storyKey, st.ID), d)
}

func (p *plans) taskDetail(a *app, st *core.Story, t *core.Task, d *doc) {
	d.text(bold, t.Title)
	d.facts(a.taskMark(st, t)+" "+state(t.Status), fmt.Sprintf("task %d", t.ID))
	d.section("Details", t.Details)
	d.section("Note", t.Note)
	d.section("Part of", storyName(st))
	if t.UpdatedBy != "" {
		by := t.UpdatedBy
		for _, c := range st.Contributors {
			if c.Agent == t.UpdatedBy && !t.UpdatedAt.Before(c.From) {
				by = c.String()
			}
		}
		d.text(dim, fmt.Sprintf("\nLast changed by %s · %s", by, ago(t.UpdatedAt, a.now)))
	}
}

// activity adds the history, once the history of this row has been loaded.
func (p *plans) activity(a *app, key string, d *doc) {
	if a.data.about != key || len(a.data.activity) == 0 {
		return
	}
	d.heading("Activity")
	for _, e := range a.data.activity {
		mark := dim.Render(middleDot)
		if e.Kind == "note" {
			mark = cyan.Render(middleDot)
		}
		d.entry(mark, e.Text, oneLine(e.By())+dot+ago(e.At, a.now))
	}
}
