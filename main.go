// Command agenda plans and tracks work done by agents.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/launch"
	"github.com/anirudh-janga/agenda/internal/logfile"
	"github.com/anirudh-janga/agenda/internal/mcpserver"
	"github.com/anirudh-janga/agenda/internal/scheduler"
	"github.com/anirudh-janga/agenda/internal/tui"
)

// The plugin's skills are built in, so the server can offer them as prompts.
//
//go:embed plugin/skills
var pluginFiles embed.FS

func skills() fs.FS {
	sub, err := fs.Sub(pluginFiles, "plugin/skills")
	if err != nil {
		panic(err) // the path is fixed at build time
	}
	return sub
}

const usage = `agenda plans and tracks work done by agents.

Usage:
  agenda [-config FILE] [command]

With no command, agenda opens the terminal UI and runs the MCP server while it
is open.

Commands:
  start         Attach to agenda's tmux session, or create it with smug in
                the current folder
  serve         Run the MCP server and the routines without the UI, to keep
                them going when the UI is closed
  start [plan|wave|story|task] ID...
                Open a tmux window with an agent for each story that is ready
                in the plan or wave, for the story, or for only the task
                [-with claude|agy|codex] [-folder DIR]; several agents
                separated by commas take turns. Inside tmux, windows open in
                the same session, or with -own-session in the plan's own
  agents        List the agents that can be started
  backup FILE   Copy the database to a new file, even while the server runs
  init          Write a config file and register the MCP server in user scope
  version       Print the version

The config file is $AGENDA_CONFIG, or ~/.config/agenda/config.toml.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "agenda:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("agenda", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), usage) }
	configPath := flags.String("config", "", "config file")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *configPath == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*configPath = p
	}

	switch cmd := flags.Arg(0); cmd {
	case "serve":
		return serve(ctx, *configPath)
	case "start":
		if flags.NArg() == 1 {
			return openSession(*configPath)
		}
		return start(ctx, *configPath, flags.Args()[1:], out)
	case "agents":
		return listAgents(*configPath, out)
	case "backup":
		return backup(ctx, *configPath, flags.Arg(1), out)
	case "init":
		return initConfig(ctx, *configPath, out)
	case "version":
		fmt.Fprintln(out, version())
		return nil
	case "":
		return openTUI(ctx, *configPath)
	case "help":
		fmt.Fprint(out, usage)
		return nil
	default:
		return fmt.Errorf("unknown command %q; try \"agenda help\"", cmd)
	}
}

// open loads the config and opens the database it names.
func open(ctx context.Context, configPath string) (config.Config, *core.Store, error) {
	c, err := config.Load(configPath)
	if err != nil {
		return c, nil, err
	}
	store, err := core.Open(ctx, c.Database.Path)
	return c, store, err
}

// openTUI shows the UI and runs the server behind it, unless another agenda
// already does.
func openTUI(ctx context.Context, configPath string) error {
	c, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	server := &embedded{listen: func() (net.Listener, error) { return net.Listen("tcp", c.Server.Addr) },
		serve: func(ctx context.Context, l net.Listener) error { return serveOn(ctx, c, store, l) }, retry: takeOver}
	serverCtx, stop := context.WithCancel(ctx)
	var background sync.WaitGroup
	defer background.Wait() // before the store closes
	defer stop()
	background.Go(func() { server.run(serverCtx) })
	return tui.Run(ctx, tui.Options{Store: store, Launch: launch.New(store, c.Launch), Refresh: time.Duration(c.TUI.Refresh),
		Theme: c.TUI.Theme, Animate: c.TUI.Animations, Addr: c.Server.Addr, LogPath: logfile.Path(c.Database.Path), Problem: server.problem})
}

// takeOver is how often the UI checks whether the server that it relies on has
// stopped. It leaves "agenda serve" time to restart.
const takeOver = 5 * time.Second

// embedded is the server inside the UI. When the address is taken, most likely
// by another agenda, it waits for its turn.
type embedded struct {
	listen func() (net.Listener, error)
	serve  func(context.Context, net.Listener) error
	retry  time.Duration
	failed atomic.Pointer[string]
}

func (e *embedded) run(ctx context.Context) {
	for {
		l, err := e.listen()
		if err == nil {
			e.failed.Store(nil)
			err = e.serve(ctx, l)
		}
		if err != nil {
			why := "server: " + err.Error()
			e.failed.Store(&why)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(e.retry):
		}
	}
}

// problem says why the server is not running here, or "".
func (e *embedded) problem() string {
	if why := e.failed.Load(); why != nil {
		return *why
	}
	return ""
}

func serve(ctx context.Context, configPath string) error {
	c, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	l, err := net.Listen("tcp", c.Server.Addr)
	if err != nil {
		return fmt.Errorf("%w (is agenda already running? Its UI is a server too)", err)
	}
	return serveOn(ctx, c, store, l, slog.NewTextHandler(os.Stderr, nil))
}

// serveOn runs the MCP server and everything that works in the background
// until ctx is cancelled. It logs to the log file, and to the handlers in also.
func serveOn(ctx context.Context, c config.Config, store *core.Store, l net.Listener, also ...slog.Handler) error {
	defer l.Close()
	file, err := logfile.Open(logfile.Path(c.Database.Path))
	if err != nil {
		return err
	}
	defer file.Close()
	log := slog.New(slog.NewMultiHandler(append(also,
		slog.NewJSONHandler(file, &slog.HandlerOptions{Level: slog.LevelDebug}))...))
	handler, err := mcpserver.Handler(mcpserver.Options{Store: store, Token: c.Server.Token,
		Version: version(), Timezone: c.Scheduler.Timezone, Skills: skills(), Log: log})
	if err != nil {
		return err
	}
	log.Info("serving", "url", fmt.Sprintf("http://%s/mcp", l.Addr()), "database", c.Database.Path)
	ctx, cancel := context.WithCancel(ctx)
	var background sync.WaitGroup
	defer background.Wait() // before the log and the store close
	defer cancel()
	background.Go(func() { launch.New(store, c.Launch).Run(ctx, log) })
	if c.Scheduler.Enabled {
		background.Go(func() { scheduler.Run(ctx, store, log) })
	} else {
		log.Warn("routines are off: scheduler.enabled is false")
	}
	if err := mcpserver.Serve(ctx, l, handler, log); err != nil {
		log.Error("the server failed", "error", err)
		return err
	}
	log.Info("stopped")
	return nil
}

// start opens a window for each story or task. Several agents take turns.
func start(ctx context.Context, configPath string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("agenda start", flag.ContinueOnError)
	with := flags.String("with", "", "agent to start: claude, agy or codex, or several separated by commas to take turns")
	folder := flags.String("folder", "", "folder to work in; by default the plan's, or else this one")
	own := flags.Bool("own-session", false, "inside tmux, use the plan's own session instead of this one")
	type item struct {
		kind launch.Kind
		id   int64
	}
	var items []item
	kind := launch.Story
	for { // flags may come before or after the IDs
		if err := flags.Parse(args); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if flags.NArg() == 0 {
			break
		}
		arg := flags.Arg(0)
		args = flags.Args()[1:]
		switch k := launch.Kind(arg); k {
		case launch.Plan, launch.Wave, launch.Story, launch.Task:
			kind = k
			continue
		}
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil {
			return fmt.Errorf("%q is not an ID, or one of plan, wave, story and task", arg)
		}
		items = append(items, item{kind, id})
	}
	if len(items) == 0 {
		return errors.New("say what to start: agenda start [plan|wave|story|task] ID")
	}
	c, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	plans, err := store.Plans(ctx, core.PlanDraft, core.PlanActive, core.PlanPaused, core.PlanDone, core.PlanArchived)
	if err != nil {
		return err
	}
	r := launch.Request{Actor: core.User, Agents: strings.Split(*with, ","), Folder: *folder, Fallback: ".", OwnSession: *own}
	for _, it := range items {
		targets, err := launch.Targets(plans, it.kind, it.id)
		if err != nil {
			return fmt.Errorf("%s %d: %w", it.kind, it.id, err)
		}
		r.Targets = append(r.Targets, targets...)
	}
	windows, err := launch.New(store, c.Launch).Start(ctx, r)
	for _, w := range windows {
		where := "a new window"
		if session := r.Session(w.PlanID); session != "" {
			where = "tmux session " + session
		}
		fmt.Fprintf(out, "Started %s on story %d in %s\n", w.Agent, w.StoryID, where)
	}
	return err
}

func listAgents(configPath string, out io.Writer) error {
	c, err := config.Load(configPath)
	if err != nil {
		return err
	}
	l := launch.New(nil, c.Launch)
	agents := l.Agents()
	if len(agents) == 0 {
		fmt.Fprintf(out, "No agents are set up. To start agents, add this to %s:\n\n%s", configPath, config.AgentSettings)
		return nil
	}
	for _, a := range agents {
		state := "ready"
		if !a.Found {
			state = fmt.Sprintf("not found: %s is not on PATH", a.Command)
		} else if a.Name == l.Default {
			state = "ready, default"
		}
		fmt.Fprintf(out, "%-14s %s\n", a.Name, state)
	}
	return nil
}

func backup(ctx context.Context, configPath, path string, out io.Writer) error {
	if path == "" {
		return errors.New("say where to write it: agenda backup FILE")
	}
	_, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Backup(ctx, path); err != nil {
		return err
	}
	fmt.Fprintln(out, "Wrote", path)
	return nil
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
