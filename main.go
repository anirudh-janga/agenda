// Command agenda plans and tracks work done by agents.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/mcpserver"
)

const usage = `agenda plans and tracks work done by agents.

Usage:
  agenda [-config FILE] <command>

Commands:
  serve     Run the MCP server that agents connect to
  init      Write a config file with the defaults
  version   Print the version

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
	case "init":
		return initConfig(*configPath, out)
	case "version":
		fmt.Fprintln(out, version())
		return nil
	case "", "help":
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

func serve(ctx context.Context, configPath string) error {
	c, err := config.Load(configPath)
	if err != nil {
		return err
	}
	store, err := core.Open(ctx, c.Database.Path)
	if err != nil {
		return err
	}
	defer store.Close()
	l, err := net.Listen("tcp", c.Server.Addr)
	if err != nil {
		return fmt.Errorf("%w (is agenda already running?)", err)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	log.Info("serving", "url", fmt.Sprintf("http://%s/mcp", l.Addr()), "database", c.Database.Path)
	return mcpserver.Serve(ctx, l, mcpserver.Handler(store, c.Server.Token, version(), log))
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
