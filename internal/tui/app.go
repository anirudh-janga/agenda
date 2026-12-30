// Package tui is agenda's terminal interface. It reads the database through
// core, on a timer, and draws what it finds.
package tui

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/launch"
	"github.com/anirudh-janga/agenda/internal/logfile"
)

// Options configures the interface.
type Options struct {
	Launch  *launch.Launcher // starts agents; nil when that is not possible
	Store   *core.Store
	Refresh time.Duration
	// Addr is where the MCP server should be listening.
	Addr string
	// LogPath is the server's log file.
	LogPath string
	// Problem says why this process cannot run the server, or "".
	Problem func() string
	// Theme is "light", "dark", or "auto" to ask the terminal.
	Theme string
	// Animate moves the marks of what is under way.
	Animate bool
}

// Run shows the interface until the user quits.
func Run(ctx context.Context, o Options) error {
	a := newApp(ctx, o)
	a.report = launch.InRex()
	_, err := tea.NewProgram(a, tea.WithContext(ctx)).Run()
	if a.report {
		fmt.Print(clearStatus)
	}
	return err
}

// row is one selectable entry in a list. Its key identifies it across refreshes.
type row struct {
	key    string
	depth  int
	branch bool   // has children, whether shown or not
	mark   string // one cell, drawn before the title
	title  string
	facts  string // from dots
}

// height is 2 when the facts go under the title. A single fact goes next to it.
func (r row) height() int {
	if strings.Contains(ansi.Strip(r.facts), dot) {
		return 2
	}
	return 1
}

// screen is one tab: a list, and a dialog with the details of the selected row.
type screen interface {
	name() string
	// rows builds the list from the latest data.
	rows(a *app) []row
	// detail describes the selected row.
	detail(a *app, key string, d *doc)
	// empty is shown when there are no rows.
	empty(a *app) string
	// key handles a key press that the app does not handle itself.
	key(a *app, key, selected string) tea.Cmd
	// hints lists the screen's own keys for the footer.
	hints(a *app) string
}

// list is a screen's cursor and scroll state.
type list struct {
	rows     []row
	cursor   int
	top      int // first visible row
	scroll   int // first visible detail line
	detailed []string
}

// follow scrolls as little as needed to show the selected row in full, and
// leaves no space at the end that rows above could fill.
func (l *list) follow(height int) {
	l.top = max(0, min(l.top, l.cursor))
	used := 0
	for _, r := range l.rows[l.top:min(l.cursor+1, len(l.rows))] {
		used += r.height()
	}
	for ; used > height && l.top < l.cursor; l.top++ {
		used -= l.rows[l.top].height()
	}
	for _, r := range l.rows[min(l.cursor+1, len(l.rows)):] {
		used += r.height()
	}
	for ; l.top > 0 && used+l.rows[l.top-1].height() <= height; l.top-- {
		used += l.rows[l.top-1].height()
	}
}

// page is how many rows to move so that one stays in view.
func (l *list) page(height int) int {
	n := 0
	for _, r := range l.rows[l.top:] {
		if height -= r.height(); height < 0 {
			break
		}
		n++
	}
	return max(1, n-1)
}

func (l *list) selected() string {
	if l.cursor < len(l.rows) {
		return l.rows[l.cursor].key
	}
	return ""
}

type app struct {
	Options
	ctx     context.Context
	now     time.Time
	screens []screen
	lists   []list
	tab     int
	dialog  bool // the details of the selected row are open
	help    bool
	form    *form  // open dialog, or nil
	notice  string // result of the last action, shown until the next key
	failed  bool   // the notice is an error
	width   int
	height  int
	data    data
	loaded  bool
	err     error
	report  bool   // tell a Rex terminal how things are
	told    string // the last status reported

	frame     int  // of everything that moves
	animating bool // the next frame is on its way
}

// data is one consistent-enough picture of the database.
type data struct {
	plans    []*core.Plan
	agents   []*core.Agent
	windows  []*core.Window
	activity []*core.Activity
	// contents holds the plans of the revisions that are open or selected, by
	// their ID. They never change, so the next load reuses them.
	contents map[int64]*core.NewPlan
	// about is the row that activity belongs to.
	about    string
	stats    *core.Stats
	problems []logfile.Entry // warnings and errors in the log, newest first
	server   bool
	// problem is what keeps the server or its log from working.
	problem string
}

type loadedMsg struct {
	data
	err error
	at  time.Time
}

type tickMsg struct{}

// doneMsg reports the result of something the user asked for.
type doneMsg struct {
	notice string
	err    error
}

// activeFor is how recently an agent must have called to count as active.
const activeFor = 2 * time.Minute

func newApp(ctx context.Context, o Options) *app {
	a := &app{Options: o, ctx: ctx, screens: []screen{newPlans(), stats{}}}
	a.lists = make([]list, len(a.screens))
	return a
}

func (a *app) Init() tea.Cmd { return tea.Batch(a.askBackground(), a.load(), a.tick(), a.animate()) }

// askBackground asks the terminal for its background color, unless the user
// has already said which theme they want.
func (a *app) askBackground() tea.Cmd {
	switch a.Theme {
	case "light":
		use(lightPalette)
		return nil
	case "dark":
		use(darkPalette)
		return nil
	}
	return tea.RequestBackgroundColor
}

func (a *app) tick() tea.Cmd {
	return tea.Tick(a.Refresh, func(time.Time) tea.Msg { return tickMsg{} })
}

// load reads everything the screens show. It runs outside the update loop, so
// it only touches values copied here.
func (a *app) load() tea.Cmd {
	ctx, store, addr, logPath, problem := a.ctx, a.Store, a.Addr, a.LogPath, a.Problem
	about := a.lists[0].selected()
	known, wanted := a.data.contents, map[int64]bool{}
	if kind, id := parseKey(about); kind == revisionKey {
		wanted[id] = true
	}
	for _, plan := range a.data.plans {
		for _, r := range plan.Revisions {
			if a.isOpen(makeKey(revisionKey, r.ID)) {
				wanted[r.ID] = true
			}
		}
	}
	return func() tea.Msg {
		m := loadedMsg{at: time.Now()}
		m.server = serverUp(ctx, addr)
		if !m.server && problem != nil {
			m.problem = problem()
		}
		if logPath != "" {
			entries, err := logfile.Read(logPath, logLimit)
			if err != nil && m.problem == "" {
				m.problem = err.Error()
			}
			m.problems = slices.DeleteFunc(entries, func(e logfile.Entry) bool { return e.Level < slog.LevelWarn })
		}
		m.about = about
		if m.plans, m.err = store.Plans(ctx, core.PlanDraft, core.PlanActive, core.PlanPaused, core.PlanDone, core.PlanArchived); m.err != nil {
			return m
		}
		if m.agents, m.err = store.Agents(ctx); m.err != nil {
			return m
		}
		if m.windows, m.err = store.Windows(ctx); m.err != nil {
			return m
		}
		if m.stats, m.err = store.Stats(ctx); m.err != nil {
			return m
		}
		switch kind, id := parseKey(about); kind {
		case planKey:
			m.activity, m.err = store.PlanActivity(ctx, id, 30)
		case storyKey:
			m.activity, m.err = store.StoryActivity(ctx, id, 50)
		}
		if m.err != nil {
			return m
		}
		m.contents = map[int64]*core.NewPlan{}
		for id := range wanted {
			if n := known[id]; n != nil {
				m.contents[id] = n
				continue
			}
			plan, r := findRevision(m.plans, id)
			if plan == nil || !r.Changes {
				continue
			}
			if r, m.err = store.Revision(ctx, plan.ID, r.Number); m.err != nil {
				return m
			}
			m.contents[id] = r.Plan
		}
		return m
	}
}

func serverUp(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/healthz", nil)
	if err != nil {
		return false
	}
	// No proxy: this is a server on this machine.
	res, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	before := a.lists[0].selected()
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		if msg.IsDark() {
			use(darkPalette)
		} else {
			use(lightPalette)
		}
	case tea.FocusMsg:
		// The theme may have changed while the user was elsewhere.
		return a, a.askBackground()
	case tickMsg:
		return a, tea.Batch(a.load(), a.tick())
	case loadedMsg:
		if msg.at.Before(a.now) {
			break // a slower read that a newer one overtook
		}
		a.err, a.now = msg.err, msg.at
		if msg.err == nil {
			a.data, a.loaded = msg.data, true
		}
		cmd = a.animate()
		if msg.err == nil {
			if status := a.status(); a.report && status != a.told {
				a.told = status
				cmd = tea.Batch(cmd, tea.Raw(status))
			}
		}
	case frameMsg:
		a.frame++
		a.animating = false
		cmd = a.animate()
	case attachMsg:
		return a, tea.ExecProcess(msg.cmd, func(err error) tea.Msg { return doneMsg{"Back from tmux", err} })
	case doneMsg:
		a.notice, a.failed = msg.notice, msg.err != nil
		if a.failed {
			a.notice = msg.err.Error()
		}
		if a.form != nil && a.form.sending {
			if a.form.sending = false; !a.failed {
				a.form = nil
			}
		}
		cmd = a.load()
	case tea.KeyPressMsg:
		a.notice = ""
		if msg.String() == "ctrl+c" {
			return a, tea.Quit
		}
		if a.form != nil {
			cmd = a.updateForm(msg)
		} else {
			cmd = a.key(msg.String())
		}
	default: // such as pasted text and the blinking of the text cursor
		if a.form != nil {
			cmd = a.updateForm(msg)
		}
	}
	a.rebuild()
	if after := a.lists[0].selected(); after != before {
		// Show the new selection's history now rather than at the next tick.
		cmd = tea.Batch(cmd, a.load())
	}
	return a, cmd
}

func (a *app) updateForm(msg tea.Msg) tea.Cmd {
	cancelled, cmd := a.form.update(msg)
	if cancelled {
		a.form = nil
	}
	return cmd
}

// do runs an action outside the update loop and shows how it went.
func (a *app) do(notice string, action func() error) tea.Cmd {
	return func() tea.Msg { return doneMsg{notice, action()} }
}

// say shows a notice.
func (a *app) say(notice string) tea.Cmd {
	return func() tea.Msg { return doneMsg{notice: notice} }
}

func (a *app) key(k string) tea.Cmd {
	if a.help {
		a.help = false
		return nil
	}
	if k == "q" && !a.dialog {
		return tea.Quit
	}
	l := &a.lists[a.tab]
	if a.dialog {
		switch k {
		case "enter", "space", "left", "right", "h", "l", "E", "C", "z":
			return nil // these change the list, which is out of reach
		}
	}
	page := l.page(a.bodyHeight() - 2)
	if a.dialog {
		page = max(1, a.bodyHeight()-3)
	}
	move := 0
	switch k {
	case "?":
		a.help = true
	case "d":
		a.dialog = !a.dialog && len(l.rows) > 0
		l.scroll = 0
	case "esc", "q":
		a.dialog = false
	case "up", "k":
		move = -1
	case "down", "j":
		move = 1
	case "pgup", "ctrl+u":
		move = -page
	case "pgdown", "ctrl+d":
		move = page
	case "home", "g":
		move = -1 << 30
	case "end", "G":
		move = 1 << 30
	default:
		if n := int(k[0] - '1'); len(k) == 1 && n >= 0 && n < len(a.screens) {
			a.tab, a.dialog = n, false
			return nil
		}
		return a.screens[a.tab].key(a, k, l.selected())
	}
	if a.dialog {
		l.scroll += move
	} else if move != 0 {
		l.cursor, l.scroll = min(max(l.cursor+move, 0), max(0, len(l.rows)-1)), 0
	}
	return nil
}

// rebuild derives rows, details and scroll positions from the current state.
func (a *app) rebuild() {
	if a.width == 0 || !a.loaded {
		return
	}
	l := &a.lists[a.tab]
	key := l.selected()
	l.rows = a.screens[a.tab].rows(a)
	if key == "" && a.tab == 0 && len(l.rows) > 1 && l.rows[0].key[0] == groupKey && l.rows[1].depth > 0 {
		l.cursor = 1 // start on the first plan and not on its group
	}
	l.cursor = min(l.cursor, max(0, len(l.rows)-1))
	for i, r := range l.rows {
		if r.key == key {
			l.cursor = i // follow the row when others appear above it
		}
	}
	l.follow(a.bodyHeight() - 2)

	if l.selected() != key {
		a.dialog = false // the row it described is gone
	}
	if !a.dialog {
		return
	}
	width, height := a.dialogSize()
	d := doc{width: width - 4}
	a.screens[a.tab].detail(a, key, &d)
	l.detailed = d.lines
	l.scroll = max(0, min(l.scroll, len(l.detailed)-(height-2)))
}

// dialogSize is the largest a dialog may be. It leaves some of the list in
// view where there is room, and keeps lines short enough to read.
func (a *app) dialogSize() (width, height int) {
	width, height = a.width, a.bodyHeight()
	if width >= 60 {
		width = min(width-8, 100)
	}
	if height >= 16 {
		height -= 2
	}
	return width, height
}

func (a *app) bodyHeight() int { return a.height - 2 }

func (a *app) View() tea.View {
	v := tea.NewView(a.render())
	v.AltScreen = true
	v.ReportFocus = true
	v.WindowTitle = "agenda"
	return v
}

func (a *app) render() string {
	switch {
	case a.width == 0:
		return ""
	case a.width < 30 || a.height < 8:
		return fit("agenda needs a bigger window", a.width)
	case !a.loaded && a.err == nil:
		return a.wait("Loading…")
	}
	body := a.body()
	if a.help {
		body = panel("Help", strings.Split(a.helpText(), "\n"), a.width, a.bodyHeight(), true)
	}
	return a.header() + "\n" + body + "\n" + a.footer()
}

// activeAgents counts the agents that called recently and are not stopped by a
// usage limit.
func (a *app) activeAgents() int {
	n := 0
	for _, ag := range a.data.agents {
		if ag.LimitedUntil.IsZero() && a.now.Sub(ag.LastSeen) < activeFor {
			n++
		}
	}
	return n
}

func (a *app) header() string {
	left := badge.Render(" agenda ")
	for i, s := range a.screens {
		label := fmt.Sprintf(" %d %s ", i+1, s.name())
		if n := a.waiting(); n > 0 && s.name() == "Plans" {
			label = fmt.Sprintf(" %d %s (%d) ", i+1, s.name(), n)
		}
		if i == a.tab {
			left += bold.Underline(true).Render(label)
		} else {
			left += dim.Render(label)
		}
	}
	right := red.Render("○ server off")
	if a.data.server {
		active := ""
		if n := a.activeAgents(); n > 0 {
			active = dim.Render(count(n, "agent") + " active ")
		}
		// The tabs matter most, then the agents, then the address.
		up := green.Render(disc)
		for _, right = range []string{active + up + dim.Render(" "+a.Addr), active + up, up} {
			if ansi.StringWidth(left)+ansi.StringWidth(right)+2 <= a.width {
				break
			}
		}
	}
	return spread(left, right+" ", a.width)
}

func (a *app) footer() string {
	if a.err != nil {
		return fit(red.Render(" "+oneLine(a.err.Error())), a.width)
	}
	if a.notice != "" {
		style := green
		if a.failed {
			style = red
		}
		return fit(style.Render(" "+oneLine(a.notice)), a.width)
	}
	if a.data.problem != "" && a.form == nil {
		return fit(red.Render(" "+oneLine(a.data.problem)), a.width)
	}
	if a.form != nil && a.form.sending {
		return fit(" "+a.wait("Sending…"), a.width)
	}
	if a.form != nil {
		return fit(dim.Render(" ctrl+s send  tab next field  esc cancel"), a.width)
	}
	hints := a.screens[a.tab].hints(a)
	if a.dialog {
		return fit(dim.Render(" ↑↓ scroll  d or esc close"), a.width)
	}
	return spread(dim.Render(" "+hints), dim.Render("d details  ? help  q quit "), a.width)
}

// body is the list, with the open dialog on top. A form hides the details.
func (a *app) body() string {
	width, tallest := a.dialogSize()
	if a.form != nil {
		return overlay(a.list(false), a.form.render(width, tallest))
	}
	if !a.dialog {
		return a.list(true)
	}
	l := &a.lists[a.tab]
	title := "Details"
	if hidden := len(l.detailed) - (tallest - 2); hidden > 0 {
		title += fmt.Sprintf(" %d%%", l.scroll*100/hidden)
	}
	return overlay(a.list(false), panel(title, pad(l.detailed[l.scroll:]), width, min(tallest, len(l.detailed)+2), true))
}

func (a *app) list(focused bool) string {
	l := &a.lists[a.tab]
	height := a.bodyHeight()
	if len(l.rows) == 0 {
		d := doc{width: a.width - 4}
		d.text(plain, a.screens[a.tab].empty(a))
		return panel(a.screens[a.tab].name(), pad(d.lines), a.width, height, focused)
	}

	tree := slices.ContainsFunc(l.rows, func(r row) bool { return r.branch })
	var lines []string
	for i := l.top; i < len(l.rows) && len(lines) < height-2; i++ {
		lines = append(lines, a.lines(l.rows[i], i == l.cursor, tree, a.width-2)...)
	}
	listTitle := fmt.Sprintf("%s %d/%d", a.screens[a.tab].name(), l.cursor+1, len(l.rows))
	return panel(listTitle, lines, a.width, height, focused)
}

func (a *app) lines(r row, selected, tree bool, width int) []string {
	bar, title := " ", r.title
	if selected {
		bar, title = cyan.Render("▎"), bold.Render(ansi.Strip(r.title))
	}
	marker := ""
	if tree {
		marker = "  "
	}
	if r.branch {
		marker = "▸ "
		if a.isOpen(r.key) {
			marker = "▾ "
		}
	}
	indent := strings.Repeat("  ", r.depth)
	first := bar + indent + dim.Render(marker) + r.mark + " "
	if r.height() == 1 {
		// The title gives way, so that the state stays in view.
		facts := dim.Render(dot) + r.facts
		room := max(0, width-1-ansi.StringWidth(first+facts))
		return []string{fit(first+ansi.Truncate(title, room, "…")+facts, width)}
	}
	under := bar + strings.Repeat(" ", ansi.StringWidth(first)-1)
	return []string{fit(first+title, width-1), fit(under+r.facts, width-1)}
}

func pad(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = " " + l
	}
	return out
}

// overlay centers box on top of back, which is dimmed.
func overlay(back, box string) string {
	lines, over := strings.Split(back, "\n"), strings.Split(box, "\n")
	top := (len(lines) - len(over)) / 2
	for i, line := range lines {
		line = ansi.Strip(line)
		if i < top || i >= top+len(over) {
			lines[i] = dim.Render(line)
			continue
		}
		o := over[i-top]
		total, width := ansi.StringWidth(line), ansi.StringWidth(o)
		left := (total - width) / 2
		// A wide character cut in half leaves a gap, which fit fills.
		right := total - left - width
		tail := ansi.TruncateLeft(line, total-right, "")
		tail = strings.Repeat(" ", max(0, right-ansi.StringWidth(tail))) + fit(tail, min(right, ansi.StringWidth(tail)))
		head := ansi.Truncate(line, left, "")
		lines[i] = dim.Render(fit(head, left)) + o + dim.Render(tail)
	}
	return strings.Join(lines, "\n")
}

// helpText explains the keys, with those that start one agent as configured.
func (a *app) helpText() string {
	line := ""
	if a.Launch != nil && len(a.Launch.Keys) > 0 {
		keys := slices.Sorted(maps.Keys(a.Launch.Keys))
		var names []string
		for _, key := range keys {
			names = append(names, key+" "+a.Launch.Keys[key])
		}
		line = fmt.Sprintf("   %-17s on a story or task: %s\n", "s, then", strings.Join(names, ", "))
	}
	return strings.Replace(helpText, "{starts}\n", line, 1)
}

const helpText = `
 Acting
   a                 make a revision final
   v                 record the result of a human check
   L  R  x           add a link; set the repository; remove a link
   s                 start agents on a plan, wave, story or task
{starts}
   o                 go to the window of a story
   z                 zen mode: show only active plans, or all of them

 Moving
   ↑ ↓  or  j k      move the selection
   → ←  or  l h      open and close
   enter             open or close; show details if there is no more
   E  C              open or close all plans
   g  G              first and last
   PgUp PgDn         one page
   d                 open the details; d or esc closes them
   1 to 2            switch screens

 Marks
   ⠹ an agent is working on it now
   ○ not started, or not running     ● started, open or active
   ✓ done                            ✗ blocked or failed
   – cancelled, skipped or archived  ! waits for you, or a warning

 Press any key to close.`
