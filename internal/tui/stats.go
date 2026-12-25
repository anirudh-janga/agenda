package tui

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anirudh-janga/agenda/internal/core"
)

const (
	logLimit   = 500 // how many log entries are searched for problems
	statsDays  = 14  // how many days the details go back
	meterWidth = 24
)

// The rows of the stats screen.
const (
	statPlans    = "plans"
	statStories  = "stories"
	statTasks    = "tasks"
	statChecks   = "checks"
	statPace     = "pace"
	statCalls    = "calls"
	statAgents   = "agents"
	statMessages = "messages"
	statRoutines = "routines"
	statLog      = "log"
)

// The order in which statuses are listed.
var (
	planStatuses  = []string{core.PlanDraft, core.PlanActive, core.PlanPaused, core.PlanDone, core.PlanArchived}
	storyStatuses = []string{core.StoryDone, core.StoryVerifying, core.StoryInProgress, core.StoryBlocked, core.StoryTodo, core.StoryCancelled}
	taskStatuses  = []string{core.TaskDone, core.TaskDoing, core.TaskTodo, core.TaskSkipped}
	checkStatuses = []string{core.CheckPassed, core.CheckFailed, core.CheckPending}
)

// stats counts what there is and what has happened, one subject in each row.
type stats struct{}

func (stats) name() string                     { return "Stats" }
func (stats) hints(*app) string                { return "" }
func (stats) empty(*app) string                { return "" } // it always has rows
func (stats) key(*app, string, string) tea.Cmd { return nil }

// tally counts things by their status.
type tally map[string]int

func (t tally) total() (n int) {
	for _, c := range t {
		n += c
	}
	return n
}

// facts lists the statuses that occur, in the given order.
func (t tally) facts(statuses []string) string {
	var parts []string
	for _, s := range statuses {
		if t[s] > 0 {
			parts = append(parts, looks[s].style.Render(fmt.Sprintf("%d %s", t[s], word(s))))
		}
	}
	if len(parts) == 0 {
		return dim.Render("none yet")
	}
	return dots(parts...)
}

// work counts everything in the plans.
type work struct {
	plans, stories, tasks          tally
	acceptance, postSuccess, human tally
	finished                       []*core.Story // done, not cancelled
}

// countWork skips open work in archived plans, because nobody will do it. What
// was finished there still counts.
func countWork(plans []*core.Plan) work {
	w := work{plans: tally{}, stories: tally{}, tasks: tally{}, acceptance: tally{}, postSuccess: tally{}, human: tally{}}
	for _, p := range plans {
		w.plans[p.Status]++
		archived := p.Status == core.PlanArchived
		for _, wave := range p.Waves {
			for _, c := range wave.HumanChecks {
				if !archived || c.Status == core.CheckPassed {
					w.human[c.Status]++
				}
			}
			for _, s := range wave.Stories {
				if archived && !s.Closed() {
					continue
				}
				w.stories[s.Status]++
				if s.Status == core.StoryCancelled {
					continue // what was left in it is not pending
				}
				if s.Status == core.StoryDone {
					w.finished = append(w.finished, s)
				}
				for _, t := range s.Tasks {
					w.tasks[t.Status]++
				}
				for _, c := range s.Acceptance {
					w.acceptance[c.Status]++
				}
				for _, c := range s.PostSuccess {
					w.postSuccess[c.Status]++
				}
			}
		}
	}
	return w
}

func (w work) checks() tally {
	all := tally{}
	for _, t := range []tally{w.acceptance, w.postSuccess, w.human} {
		for status, n := range t {
			all[status] += n
		}
	}
	return all
}

// finishedPerDay counts finished stories by local day.
func (w work) finishedPerDay() map[string]int {
	days := map[string]int{}
	for _, s := range w.finished {
		days[s.CompletedAt.Local().Format(time.DateOnly)]++
	}
	return days
}

// typicalTime is the median time from the first claim of a story until it was
// done. It is false when nothing was finished.
func (w work) typicalTime() (time.Duration, bool) {
	var times []time.Duration
	for _, s := range w.finished {
		if !s.StartedAt.IsZero() && !s.CompletedAt.IsZero() {
			times = append(times, s.CompletedAt.Sub(s.StartedAt))
		}
	}
	if len(times) == 0 {
		return 0, false
	}
	slices.Sort(times)
	return times[len(times)/2], true
}

func duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under 1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// lastDays lists n days up to today, newest first.
func lastDays(now time.Time, n int) []string {
	days := make([]string, n)
	for i := range days {
		days[i] = now.Local().AddDate(0, 0, -i).Format(time.DateOnly)
	}
	return days
}

// callsPerDay counts tool calls by local day.
func callsPerDay(s *core.Stats) map[string]int {
	days := map[string]int{}
	for _, t := range s.Days {
		days[t.Name] = t.Calls
	}
	return days
}

func sum(days map[string]int, over []string) (n int) {
	for _, d := range over {
		n += days[d]
	}
	return n
}

// recent sums up today and the last seven days.
func recent(a *app, days map[string]int) (today, week string) {
	last := lastDays(a.now, 7)
	return fmt.Sprintf("%d today", days[last[0]]), fmt.Sprintf("%d in 7 days", sum(days, last))
}

// completion is a title with how much of something is done.
func completion(title string, done, total int) string {
	if total == 0 {
		return title
	}
	return fmt.Sprintf("%s  %s %d of %d done, %d%%", title, bar(done, total, 12), done, total, done*100/total)
}

func (stats) rows(a *app) []row {
	w, s := countWork(a.data.plans), a.data.stats
	add := func(rows *[]row, key, title, facts string) {
		*rows = append(*rows, row{key: key, mark: dim.Render(middleDot), title: title, facts: facts})
	}
	var rows []row
	add(&rows, statPlans, fmt.Sprintf("Plans  %d", w.plans.total()), w.plans.facts(planStatuses))
	add(&rows, statStories, completion("Stories", w.stories[core.StoryDone], w.stories.total()-w.stories[core.StoryCancelled]), w.stories.facts(storyStatuses))
	add(&rows, statTasks, completion("Tasks", w.tasks[core.TaskDone], w.tasks.total()-w.tasks[core.TaskSkipped]), w.tasks.facts(taskStatuses))
	add(&rows, statChecks, fmt.Sprintf("Checks  %d", w.checks().total()), w.checks().facts(checkStatuses))

	today, week := recent(a, w.finishedPerDay())
	typical := ""
	if d, ok := w.typicalTime(); ok {
		typical = "typically " + duration(d) + " from claim to done"
	}
	add(&rows, statPace, "Stories finished", dots(today, week, typical))

	today, week = recent(a, callsPerDay(s))
	refused := ""
	if s.Calls.Refused > 0 {
		refused = yellow.Render(fmt.Sprintf("%d refused", s.Calls.Refused))
	}
	add(&rows, statCalls, fmt.Sprintf("Tool calls  %d", s.Calls.Calls), dots(today, week, refused))

	holding := 0
	for _, ag := range a.data.agents {
		if len(ag.Stories) > 0 {
			holding++
		}
	}
	add(&rows, statAgents, fmt.Sprintf("Agents  %d", len(a.data.agents)),
		dots(fmt.Sprintf("%d active", a.activeAgents()), fmt.Sprintf("%d holding stories", holding)))
	add(&rows, statMessages, fmt.Sprintf("Messages  %d", s.Sent),
		dots(fmt.Sprintf("%d acked", s.Sent-s.Unacked), fmt.Sprintf("%d waiting", s.Unacked)))

	paused := 0
	for _, r := range a.data.routines {
		if r.Paused {
			paused++
		}
	}
	add(&rows, statRoutines, fmt.Sprintf("Routines  %d", len(a.data.routines)),
		dots(fmt.Sprintf("%d scheduled", len(a.data.routines)-paused), fmt.Sprintf("%d paused", paused)))

	errors, warnings := 0, 0
	for _, e := range a.data.problems {
		if e.Level >= slog.LevelError {
			errors++
		} else {
			warnings++
		}
	}
	mark, facts := dim.Render(middleDot), dim.Render("no recent problems")
	switch {
	case errors > 0:
		mark, facts = red.Render(cross), dots(red.Render(count(errors, "error")), yellow.Render(count(warnings, "warning")))
	case warnings > 0:
		mark, facts = yellow.Render(exclamation), yellow.Render(count(warnings, "warning"))
	}
	return append(rows, row{key: statLog, mark: mark, title: "Server log", facts: facts})
}

func agentState(a *app, ag *core.Agent) (mark, status string) {
	if !ag.LimitedUntil.IsZero() {
		return yellow.Render(disc), limitedFact(a, ag.LimitedUntil)
	}
	if a.now.Sub(ag.LastSeen) < activeFor {
		return green.Render(disc), "active"
	}
	return dim.Render(circle), "quiet"
}

// meter is one line of a bar chart.
type meter struct {
	name  string
	n     int
	note  string
	style lipgloss.Style
}

// chart draws the meters to the scale of the largest.
func (d *doc) chart(meters []meter) {
	most, widest := 0, 0
	for _, m := range meters {
		most, widest = max(most, m.n), max(widest, ansi.StringWidth(m.name))
	}
	widest = min(widest, max(8, d.width-meterWidth-20))
	digits := len(fmt.Sprint(most))
	for _, m := range meters {
		length := 0
		if m.n > 0 {
			length = max(1, m.n*meterWidth/most)
		}
		line := fit(m.name, widest) + fmt.Sprintf("  %*d ", digits, m.n) + m.style.Render(strings.Repeat("━", length))
		if m.note != "" {
			line += " " + yellow.Render(m.note)
		}
		d.raw(ansi.Truncate(line, d.width, "…"))
	}
}

func (d *doc) statuses(title string, t tally, statuses []string) {
	d.heading(title)
	if t.total() == 0 {
		d.text(dim, "None yet")
		return
	}
	var meters []meter
	for _, s := range statuses {
		meters = append(meters, meter{name: word(s), n: t[s], style: looks[s].style})
	}
	d.chart(meters)
}

func (d *doc) perDay(now time.Time, days map[string]int) {
	d.heading(fmt.Sprintf("Last %d days", statsDays))
	var meters []meter
	for _, day := range lastDays(now, statsDays) {
		t, _ := time.Parse(time.DateOnly, day) // written by lastDays
		meters = append(meters, meter{name: t.Format("Mon _2 Jan"), n: days[day], style: blue})
	}
	d.chart(meters)
}

func (d *doc) calls(title string, list []core.Tally) {
	d.heading(title)
	var meters []meter
	for _, t := range list {
		m := meter{name: oneLine(t.Name), n: t.Calls, style: blue}
		if t.Refused > 0 {
			m.note = fmt.Sprintf("%d refused", t.Refused)
		}
		meters = append(meters, m)
	}
	d.chart(meters)
}

func (stats) detail(a *app, key string, d *doc) {
	w, s := countWork(a.data.plans), a.data.stats
	switch key {
	case statPlans:
		d.text(bold, "Plans")
		d.statuses("By status", w.plans, planStatuses)
		d.heading("Stories closed")
		if len(a.data.plans) == 0 {
			d.text(dim, "No plans yet")
		}
		for _, p := range a.data.plans {
			closed, total := p.Progress()
			d.entry(glyph(p.Status), p.Title, fmt.Sprintf("%d of %d", closed, total))
		}
	case statStories:
		d.text(bold, "Stories")
		d.statuses("By status", w.stories, storyStatuses)
		d.text(dim, "\nOpen stories of archived plans are left out.")
	case statTasks:
		d.text(bold, "Tasks")
		d.statuses("By status", w.tasks, taskStatuses)
		d.text(dim, "\nTasks of cancelled stories are left out, and so are those of open stories in archived plans.")
	case statChecks:
		d.text(bold, "Checks")
		d.statuses("Acceptance criteria", w.acceptance, checkStatuses)
		d.statuses("Post-success checks", w.postSuccess, checkStatuses)
		d.statuses("Human checks", w.human, checkStatuses)
	case statPace:
		d.text(bold, "Stories finished")
		if t, ok := w.typicalTime(); ok {
			d.text(dim, "Half of them took "+duration(t)+" or less from the first claim until every check had passed.")
		}
		d.perDay(a.now, w.finishedPerDay())
		by := map[string]int{}
		for _, st := range w.finished {
			by[oneLine(st.Assignee)]++
		}
		var meters []meter
		for name, n := range by {
			meters = append(meters, meter{name: name, n: n, style: green})
		}
		slices.SortFunc(meters, func(x, y meter) int {
			if x.n != y.n {
				return y.n - x.n
			}
			return strings.Compare(x.name, y.name)
		})
		if len(meters) > 0 {
			d.heading("By the agent that finished them")
			d.chart(meters)
		}
	case statCalls:
		d.text(bold, "Tool calls")
		if s.Since == "" {
			d.text(dim, "None yet. Calls are counted from this version of agenda on.")
			return
		}
		d.text(dim, "Counted since "+s.Since)
		d.perDay(a.now, callsPerDay(s))
		d.calls("By tool", s.Tools)
		d.calls("By agent", s.Callers)
	case statAgents:
		d.text(bold, "Agents")
		d.heading("Seen last")
		if len(a.data.agents) == 0 {
			d.text(dim, "None yet")
		}
		for _, ag := range a.data.agents {
			mark, status := agentState(a, ag)
			d.entry(mark, ag.Name, ansi.Strip(status), "seen "+ago(ag.LastSeen, a.now), "holding "+count(len(ag.Stories), "story"))
		}
	case statMessages:
		d.text(bold, "Messages")
		d.heading("By state")
		d.chart([]meter{{name: "acked", n: s.Sent - s.Unacked, style: green}, {name: "waiting", n: s.Unacked, style: yellow}})
	case statRoutines:
		d.text(bold, "Routines")
		d.heading("Next runs")
		if len(a.data.routines) == 0 {
			d.text(dim, "No routines yet")
		}
		for _, r := range a.data.routines {
			if r.Paused {
				d.entry(yellow.Render(circle), r.Name, "paused")
			} else {
				d.entry(blue.Render(disc), r.Name, until(r.NextRun, a.now))
			}
		}
	case statLog:
		d.text(bold, "Server log")
		d.text(dim, "Everything the server does is kept in "+a.LogPath)
		d.heading("Latest problems")
		if len(a.data.problems) == 0 {
			d.text(dim, "None")
		}
		for _, e := range a.data.problems {
			mark := yellow.Render(exclamation)
			if e.Level >= slog.LevelError {
				mark = red.Render(cross)
			}
			facts := []string{e.Time.Local().Format("2 Jan 15:04:05")}
			for _, attr := range e.Attrs {
				facts = append(facts, oneLine(attr.Key)+"="+oneLine(attr.Value))
			}
			d.entry(mark, e.Message, facts...)
		}
	}
}
