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
	"syscall"
	"time"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/launch"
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

With no command, agenda opens the terminal UI.

Commands:
  serve         Run the MCP server that agents connect to, and the routines
  start STORY   Open a Rex window with an agent that carries out the story
                [-with AGENT] [-folder DIR]; give several IDs to start several
  agents        List the agents that can be started
  backup FILE   Copy the database to a new file, even while the server runs
  init          Write a config file with the defaults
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
		return start(ctx, *configPath, flags.Args()[1:], out)
	case "agents":
		return listAgents(*configPath, out)
	case "backup":
		return backup(ctx, *configPath, flags.Arg(1), out)
	case "init":
		return initConfig(*configPath, out)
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

func initConfig(path string, out io.Writer) error {
	created, err := config.Init(path)
	if err != nil {
		return err
	}
	if created {
		fmt.Fprintln(out, "Wrote", path)
	} else {
		fmt.Fprintln(out, "Kept the existing", path)
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Database:", c.Database.Path)
	fmt.Fprintf(out, "Server:   http://%s/mcp\n", c.Server.Addr)
	return nil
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

func openTUI(ctx context.Context, configPath string) error {
	c, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	return tui.Run(ctx, tui.Options{Store: store, Launch: launch.New(store, c.Launch), Refresh: time.Duration(c.TUI.Refresh), Theme: c.TUI.Theme, Addr: c.Server.Addr})
}

func serve(ctx context.Context, configPath string) error {
	c, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	handler, err := mcpserver.Handler(mcpserver.Options{Store: store, Token: c.Server.Token,
		Version: version(), Timezone: c.Scheduler.Timezone, Skills: skills(), Log: log})
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", c.Server.Addr)
	if err != nil {
		return fmt.Errorf("%w (is agenda already running?)", err)
	}
	log.Info("serving", "url", fmt.Sprintf("http://%s/mcp", l.Addr()), "database", c.Database.Path)
	var background sync.WaitGroup
	defer background.Wait() // before the store closes
	background.Go(func() { launch.New(store, c.Launch).Run(ctx, log) })
	if c.Scheduler.Enabled {
		background.Go(func() { scheduler.Run(ctx, store, log) })
	} else {
		log.Warn("routines are off: scheduler.enabled is false")
	}
	return mcpserver.Serve(ctx, l, handler)
}

// start opens a window for each story. Several agents take turns.
func start(ctx context.Context, configPath string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("agenda start", flag.ContinueOnError)
	with := flags.String("with", "", "agent to start, or several separated by commas to take turns")
	folder := flags.String("folder", "", "folder to work in; by default the plan's, or else this one")
	var ids []int64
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
		id, err := strconv.ParseInt(flags.Arg(0), 10, 64)
		if err != nil {
			return fmt.Errorf("%q is not a story ID", flags.Arg(0))
		}
		ids, args = append(ids, id), flags.Args()[1:]
	}
	if len(ids) == 0 {
		return errors.New("say which story: agenda start STORY")
	}
	c, store, err := open(ctx, configPath)
	if err != nil {
		return err
	}
	defer store.Close()
	l := launch.New(store, c.Launch)
	agents := strings.Split(*with, ",")
	for i, id := range ids {
		r := launch.Request{Actor: core.User, StoryID: id, Agent: strings.TrimSpace(agents[i%len(agents)]), Folder: *folder}
		if plan, _, err := store.PlanOf(ctx, id); err != nil {
			return err
		} else if r.Folder == "" && plan.Folder == "" {
			r.Folder = "."
		}
		w, err := l.Start(ctx, r)
		if err != nil {
			return fmt.Errorf("story %d: %w", id, err)
		}
		fmt.Fprintf(out, "Started %s on story %d\n", w.Agent, id)
	}
	return nil
}

func listAgents(configPath string, out io.Writer) error {
	c, err := config.Load(configPath)
	if err != nil {
		return err
	}
	l := launch.New(nil, c.Launch)
	for _, a := range l.Agents() {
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
