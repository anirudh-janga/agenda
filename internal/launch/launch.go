// Package launch starts agents in terminal windows (tmux or Rex), one per
// story, and keeps those windows and agenda in step.
package launch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
)

const promptArg = "{prompt}"

// ErrNoAgents means that the config file sets up no agents.
var ErrNoAgents = errors.New(`no agents are set up: the config file has no [launch.agents]. "agenda agents" shows what to add`)

// terminal is a multiplexer that holds an agent's window.
type terminal interface {
	rename(ctx context.Context, w *core.Window, label string) error
	show(ctx context.Context, w *core.Window) (*exec.Cmd, error)
	capture(ctx context.Context, w *core.Window) (string, error)
	submit(ctx context.Context, w *core.Window, text string) error
	press(ctx context.Context, w *core.Window, key string) error
}

// Launcher opens and tends windows.
type Launcher struct {
	store    *core.Store
	terminal string // "auto", "tmux" or "rex"
	tmux     tmux
	rex      rex
	agents   map[string][]string
	max      int
	resume   bool // send agents back to work after a usage limit
	now      func() time.Time
	looks    map[int64]look // by window; only Sync uses it
	Default  string         // the agent to use when none is named
	// Keys start one certain agent in the UI's start dialog, by its name.
	Keys map[string]string
}

// New makes a launcher for the agents in the user's settings.
func New(store *core.Store, c config.Launch) *Launcher {
	agents, keys := maps.Clone(c.Agents), maps.Clone(c.Keys)
	maps.DeleteFunc(keys, func(_, name string) bool { return agents[name] == nil })
	return &Launcher{store: store, terminal: cmp.Or(c.Terminal, "auto"), tmux: tmux(cmp.Or(c.Tmux, "tmux")),
		rex: rex(cmp.Or(c.Rex, "rex")), agents: agents, max: c.Max, Default: c.Agent, Keys: keys,
		resume: c.Resume, now: time.Now, looks: map[int64]look{}}
}

// Terminal reports which terminal opens new agent windows: "tmux" or "rex".
func (l *Launcher) Terminal() string {
	switch l.terminal {
	case core.TerminalTmux, core.TerminalRex:
		return l.terminal
	}
	if InRex() {
		return core.TerminalRex
	}
	return core.TerminalTmux
}

func (l *Launcher) backend(w *core.Window) terminal {
	if w.Terminal == core.TerminalRex {
		return l.rex
	}
	return l.tmux
}

// Agent is a program that can be started.
type Agent struct {
	Name    string
	Command string
	Found   bool // on this process's PATH
}

// Agents lists what can be started, by name.
func (l *Launcher) Agents() []Agent {
	var list []Agent
	for _, name := range slices.Sorted(maps.Keys(l.agents)) {
		_, err := exec.LookPath(l.agents[name][0])
		list = append(list, Agent{name, l.agents[name][0], err == nil})
	}
	return list
}

// Request says what to start, and how.
type Request struct {
	Actor   string // who asks
	Targets []Target
	Agents  []string // which agents take turns; empty names mean the default
	Folder  string   // where to work; empty for the plan's folder
	// Fallback is the folder for a plan that has none yet.
	Fallback string
	Extra    string // anything the person wants to add to the instructions
	// OwnSession puts the windows in the plan's own tmux session even when
	// agenda runs in tmux. Outside tmux they always go there.
	OwnSession bool
}

// Session names the tmux session that gets the windows of a plan. It is empty
// for the session that agenda runs in.
func (r Request) Session(planID int64) string {
	if InTmux() && !r.OwnSession {
		return ""
	}
	return SessionName(planID)
}

// Start opens a window with a new agent for each target. It stops at the first
// problem, and returns the windows that it did open. The folder is remembered
// for the rest of the plan.
func (l *Launcher) Start(ctx context.Context, r Request) ([]*core.Window, error) {
	var opened []*core.Window
	for i, target := range r.Targets {
		agent := ""
		if len(r.Agents) > 0 {
			agent = strings.TrimSpace(r.Agents[i%len(r.Agents)])
		}
		w, err := l.start(ctx, r, target, cmp.Or(agent, l.Default))
		if w != nil {
			opened = append(opened, w)
		}
		if err != nil {
			if len(r.Targets) > 1 {
				err = fmt.Errorf("started %d of %d, then: %w", len(opened), len(r.Targets), err)
			}
			return opened, err
		}
	}
	return opened, nil
}

// start claims the target's story for a new agent and opens a window with it.
// It returns a window whenever one was opened, even with an error.
func (l *Launcher) start(ctx context.Context, r Request, target Target, name string) (*core.Window, error) {
	if len(l.agents) == 0 {
		return nil, ErrNoAgents
	}
	if name == "" {
		return nil, errors.New("say which agent to start, or set launch.agent in the config file")
	}
	command := l.agents[name]
	if command == nil {
		return nil, fmt.Errorf("there is no agent %q; choose from %s", name, strings.Join(slices.Sorted(maps.Keys(l.agents)), ", "))
	}
	if _, err := exec.LookPath(command[0]); err != nil {
		return nil, fmt.Errorf("%s is not installed: %q was not found on PATH", name, command[0])
	}
	term := l.Terminal()
	if term == core.TerminalRex {
		if _, err := exec.LookPath(string(l.rex)); err != nil {
			return nil, fmt.Errorf("Rex was not found: %q is not on PATH. Run agenda inside Rex, or set launch.rex", string(l.rex))
		}
	} else if _, err := exec.LookPath(string(l.tmux)); err != nil {
		return nil, fmt.Errorf("tmux was not found: %q is not on PATH. Install tmux, or set launch.tmux", string(l.tmux))
	}
	plan, _, err := l.store.PlanOf(ctx, target.storyID)
	if err != nil {
		return nil, err
	}
	folder, err := resolve(cmp.Or(r.Folder, plan.Folder, r.Fallback))
	if err != nil {
		return nil, err
	}

	// A window may have closed while nothing was watching. Rex's server stops
	// after its last one, so it may have to start again to tell.
	if err := l.sync(ctx, false, term == core.TerminalRex); err != nil {
		return nil, err
	}
	w, brief, err := l.store.ReserveWindow(ctx, r.Actor, target.storyID, name, l.max)
	if err != nil {
		return nil, err
	}
	w.Label = label(brief.Story)
	args := slices.Clone(command)
	for i, a := range args {
		if a == promptArg {
			args[i] = prompt(w, target, r.Extra)
		}
	}
	// Finish the bookkeeping even if the caller gives up now: otherwise a window
	// could be open without agenda knowing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if term == core.TerminalRex {
		err = l.openRex(ctx, plan, w, folder, args)
	} else {
		err = l.tmux.open(ctx, r.Session(plan.ID), w, folder, args)
	}
	if err != nil {
		return nil, errors.Join(err, l.store.WindowFailed(ctx, w, err))
	}
	err = l.store.WindowOpened(ctx, w)
	if folder != plan.Folder {
		err = errors.Join(err, l.store.SetPlanFolder(ctx, plan.ID, folder))
	}
	return w, err
}

// openRex puts the window in the plan's Rex session, or starts that session.
func (l *Launcher) openRex(ctx context.Context, plan *core.Plan, w *core.Window, folder string, command []string) error {
	open, err := l.store.Windows(ctx)
	if err != nil {
		return err
	}
	for _, o := range slices.Backward(open) {
		if o.PlanID != plan.ID || o.Terminal != core.TerminalRex || o.Session == "" {
			continue
		}
		err := l.rex.addWindow(ctx, o.Session, w, folder, command)
		if !errors.Is(err, errNotFound) {
			return err
		}
	}
	return l.rex.newSession(ctx, "agenda: "+short(plan.Title), w, folder, command)
}

func prompt(w *core.Window, target Target, extra string) string {
	work := `2. Carry the story all the way to done: work through its tasks, keep them current, and record real evidence for every check.
Work on this story only, and stop when it is done.`
	if target.taskID != 0 {
		work = fmt.Sprintf(`2. Do only task %[1]d of the story. Use update_tasks to set it to doing before you start, and to done with a note on the result. Leave the other tasks and the checks alone.
3. When task %[1]d is done, call release_story with what you did as the reason, so that others can go on with the story. Then stop.
Work on this task only, even if a skill says to finish the story.`, target.taskID)
	}
	p := fmt.Sprintf(`You are %[1]s, an agent working through agenda. Story %[2]d is already claimed for you.
Use the agenda MCP tools and pass agent "%[1]s" in every call. If you have an agenda-story skill, follow it.
1. Call claim_story with story_id %[2]d to get the full brief.
%[3]s If you cannot go on, use block_story and say what you need.
If you do not have the agenda tools, say so and stop.`, w.Agent, w.StoryID, work)
	if extra = strings.TrimSpace(extra); extra != "" {
		p += "\n\nThe person adds:\n" + extra
	}
	return p
}

// resolve checks a folder and makes its path absolute.
func resolve(folder string) (string, error) {
	if folder == "" {
		return "", errors.New("say which folder to work in")
	}
	if folder == "~" || strings.HasPrefix(folder, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		folder = filepath.Join(home, folder[1:])
	}
	folder, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(folder); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", folder)
	}
	return folder, nil
}

// marks are what the UI shows for each status, for the names of tmux windows.
// The UI explains each character in internal/tui/glyphs.go. These never move.
var marks = map[string]string{
	core.StoryTodo: "○", core.StoryInProgress: "●", core.StoryBlocked: "✗",
	core.StoryVerifying: "●", core.StoryDone: "✓", core.StoryCancelled: "–",
}

// label is what a tab says: the story's state, title and finished tasks.
func label(st *core.Story) string {
	s := marks[st.Status] + " " + short(st.Title)
	if len(st.Tasks) > 0 && !st.Closed() {
		done := 0
		for _, t := range st.Tasks {
			if t.Status == core.TaskDone || t.Status == core.TaskSkipped {
				done++
			}
		}
		s += fmt.Sprintf(" %d/%d", done, len(st.Tasks))
	}
	return s
}

// short makes a title fit a tab, without control characters.
func short(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > 40 {
		s = string(r[:39]) + "…"
	}
	return s
}

// Show goes to a window. For tmux when agenda does not run in the same server,
// it returns the command that attaches the person's terminal instead.
func (l *Launcher) Show(ctx context.Context, w *core.Window) (attach *exec.Cmd, err error) {
	if w.Terminal == core.TerminalRex {
		_, err := l.rex.show(ctx, w)
		if errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("the window of %s is closed", w.Agent)
		}
		return nil, err
	}
	live, err := l.tmux.panes(ctx, w.Session)
	if err != nil {
		return nil, err
	}
	if !live[w.Block] {
		return nil, fmt.Errorf("the window of %s is closed", w.Agent)
	}
	return l.tmux.show(ctx, w)
}

// reservation is how long opening a window may take.
const reservation = time.Minute

// Sync notices windows that were closed, keeps the labels of the others
// current, and gets agents past their usage limits.
func (l *Launcher) Sync(ctx context.Context) error { return l.sync(ctx, true, false) }

func (l *Launcher) sync(ctx context.Context, limits, startRex bool) error {
	windows, err := l.store.Windows(ctx)
	if err != nil {
		return err
	}
	var errs []error
	tmuxServers := map[string][]*core.Window{} // by socket
	var rexWindows []*core.Window
	for _, w := range windows {
		switch {
		case w.Block == "":
			if time.Since(w.OpenedAt) >= reservation {
				errs = append(errs, l.store.WindowClosed(ctx, w))
			}
		case w.Terminal == core.TerminalRex:
			rexWindows = append(rexWindows, w)
		default:
			tmuxServers[w.Session] = append(tmuxServers[w.Session], w)
		}
	}
	for socket, windows := range tmuxServers {
		live, err := l.tmux.panes(ctx, socket)
		if err != nil {
			errs = append(errs, err) // not reachable is not the same as closed
			continue
		}
		for _, w := range windows {
			if live[w.Block] {
				errs = append(errs, l.tend(ctx, w, limits))
			} else {
				errs = append(errs, l.store.WindowClosed(ctx, w))
			}
		}
	}
	if len(rexWindows) > 0 {
		live, err := l.rex.blocks(ctx, startRex)
		if err != nil {
			errs = append(errs, err) // not reachable is not the same as closed
		} else {
			for _, w := range rexWindows {
				if live[w.Block] {
					errs = append(errs, l.tend(ctx, w, limits))
				} else {
					errs = append(errs, l.store.WindowClosed(ctx, w))
				}
			}
		}
	}
	return errors.Join(errs...)
}

// tend updates the label of an open window and, if asked to, looks for a usage
// limit in it.
func (l *Launcher) tend(ctx context.Context, w *core.Window, limits bool) error {
	_, story, err := l.store.PlanOf(ctx, w.StoryID)
	if err != nil {
		return err
	}
	text := label(story)
	changed, err := l.store.LabelWindow(ctx, w.ID, text)
	if err == nil && changed {
		err = l.backend(w).rename(ctx, w, text)
	}
	if limits {
		err = errors.Join(err, l.watchLimit(ctx, w, story))
	}
	return err
}

// Run syncs until ctx is cancelled.
func (l *Launcher) Run(ctx context.Context, log *slog.Logger) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		problem := ""
		if err := l.Sync(ctx); err != nil && ctx.Err() == nil {
			problem = err.Error()
		}
		if problem != "" && problem != last { // once, not every few seconds
			log.Warn("could not follow the terminal windows", "error", problem)
		}
		last = problem
	}
}
