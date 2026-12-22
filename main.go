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
	"syscall"
	"time"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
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
	return tui.Run(ctx, tui.Options{Store: store, Refresh: time.Duration(c.TUI.Refresh), Theme: c.TUI.Theme, Addr: c.Server.Addr})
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
	if c.Scheduler.Enabled {
		done := make(chan struct{})
		defer func() { <-done }() // before the store closes
		go func() {
			defer close(done)
			scheduler.Run(ctx, store, log)
		}()
	} else {
		log.Warn("routines are off: scheduler.enabled is false")
	}
	return mcpserver.Serve(ctx, l, handler)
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
