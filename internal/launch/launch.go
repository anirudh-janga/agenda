// Package launch starts agents in Rex terminal windows, one per story, and
// keeps those windows and agenda in step. Rex is driven through its CLI:
// https://www.superlogical.com/rex/docs/automate/cli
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

// builtin is how each known agent starts an interactive session that begins
// with a prompt.
var builtin = map[string][]string{
	"claude":      {"claude", promptArg},
	"antigravity": {"agy", "-i", promptArg},
	"codex":       {"codex", promptArg},
	"opencode":    {"opencode", "--prompt", promptArg},
}

// Launcher opens and tends windows.
type Launcher struct {
	store   *core.Store
	rex     rex
	agents  map[string][]string
	max     int
	resume  bool // send agents back to work after a usage limit
	now     func() time.Time
	looks   map[int64]look // by window; only Sync uses it
	Default string         // the agent to use when none is named
}

// New applies the user's settings on top of the built-in agents.
func New(store *core.Store, c config.Launch) *Launcher {
	agents := maps.Clone(builtin)
	maps.Copy(agents, c.Agents)
	return &Launcher{store: store, rex: rex(c.Rex), agents: agents, max: c.Max, Default: c.Agent,
		resume: c.Resume, now: time.Now, looks: map[int64]look{}}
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

// Request is one story to start.
type Request struct {
	Actor   string // who asks
	StoryID int64
	Agent   string // which agent; empty for the default
	Folder  string // where to work; empty for the plan's folder
	Extra   string // anything the person wants to add to the instructions
}

// Start claims a story for a new agent and opens a window with it. The folder
// is remembered for the rest of the plan.
func (l *Launcher) Start(ctx context.Context, r Request) (*core.Window, error) {
	name := cmp.Or(r.Agent, l.Default)
	command := l.agents[name]
	if command == nil {
		return nil, fmt.Errorf("there is no agent %q; choose from %s", name, strings.Join(slices.Sorted(maps.Keys(l.agents)), ", "))
	}
	if _, err := exec.LookPath(command[0]); err != nil {
		return nil, fmt.Errorf("%s is not installed: %q was not found on PATH", name, command[0])
	}
	if _, err := exec.LookPath(string(l.rex)); err != nil {
		return nil, fmt.Errorf("Rex was not found: %q is not on PATH. Run agenda inside Rex, or set launch.rex", string(l.rex))
	}
	plan, _, err := l.store.PlanOf(ctx, r.StoryID)
	if err != nil {
		return nil, err
	}
	folder, err := resolve(cmp.Or(r.Folder, plan.Folder))
	if err != nil {
		return nil, err
	}

	// A window may have closed while nothing was watching. Rex's server stops
	// after its last one, so it may have to start again to tell.
	if err := l.sync(ctx, true); err != nil {
		return nil, err
	}
	w, brief, err := l.store.ReserveWindow(ctx, r.Actor, r.StoryID, name, l.max)
	if err != nil {
		return nil, err
	}
	w.Label = label(brief.Story)
	args := slices.Clone(command)
	for i, a := range args {
		if a == promptArg {
			args[i] = prompt(w, r.Extra)
		}
	}
	// Finish the bookkeeping even if the caller gives up now: otherwise a window
	// could be open without agenda knowing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := l.open(ctx, plan, w, folder, args); err != nil {
		return nil, errors.Join(err, l.store.WindowFailed(ctx, w, err))
	}
	err = l.store.WindowOpened(ctx, w)
	if folder != plan.Folder {
		err = errors.Join(err, l.store.SetPlanFolder(ctx, plan.ID, folder))
	}
	return w, err
}

// open puts the window in the plan's Rex session, or starts that session.
func (l *Launcher) open(ctx context.Context, plan *core.Plan, w *core.Window, folder string, command []string) error {
	open, err := l.store.Windows(ctx)
	if err != nil {
		return err
	}
	for _, o := range slices.Backward(open) {
		if o.PlanID != plan.ID || o.Session == "" {
			continue
		}
		err := l.rex.addWindow(ctx, o.Session, w, folder, command)
		if !errors.Is(err, errNotFound) {
			return err
		}
	}
	return l.rex.newSession(ctx, "agenda: "+short(plan.Title), w, folder, command)
}

func prompt(w *core.Window, extra string) string {
	p := fmt.Sprintf(`You are %[1]s, an agent working through agenda. Story %[2]d is already claimed for you.
Use the agenda MCP tools and pass agent "%[1]s" in every call. If you have an agenda-story skill, follow it.
1. Call claim_story with story_id %[2]d to get the full brief.
2. Carry the story all the way to done: work through its tasks, keep them current, and record real evidence for every check.
3. Before you finish each turn, call check_inbox, act on what is there and ack it.
Work on this story only, and stop when it is done. If you cannot go on, use block_story and say what you need.
If you do not have the agenda tools, say so and stop.`, w.Agent, w.StoryID)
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

var marks = map[string]string{
	core.StoryTodo: "○", core.StoryInProgress: "◐", core.StoryBlocked: "✗",
	core.StoryVerifying: "◎", core.StoryDone: "✓", core.StoryCancelled: "–",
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

// Show brings a window to the front.
func (l *Launcher) Show(ctx context.Context, w *core.Window) error {
	return l.rex.show(ctx, w)
}

// reservation is how long opening a window may take.
const reservation = time.Minute

// Sync notices windows that were closed, keeps the labels of the others
// current, and gets agents past their usage limits.
func (l *Launcher) Sync(ctx context.Context) error { return l.sync(ctx, false) }

func (l *Launcher) sync(ctx context.Context, startServer bool) error {
	windows, err := l.store.Windows(ctx)
	if err != nil || len(windows) == 0 {
		return err
	}
	live, err := l.rex.blocks(ctx, startServer)
	if err != nil {
		return err // not reachable is not the same as closed
	}
	var errs []error
	for _, w := range windows {
		if w.Block == "" && time.Since(w.OpenedAt) < reservation {
			continue
		}
		if !live[w.Block] {
			errs = append(errs, l.store.WindowClosed(ctx, w))
			continue
		}
		_, story, err := l.store.PlanOf(ctx, w.StoryID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		text := label(story)
		changed, err := l.store.LabelWindow(ctx, w.ID, text)
		if err == nil && changed {
			err = l.rex.rename(ctx, w, text)
		}
		if !startServer {
			err = errors.Join(err, l.watchLimit(ctx, w, story))
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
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
			log.Warn("could not follow the Rex windows", "error", problem)
		}
		last = problem
	}
}
