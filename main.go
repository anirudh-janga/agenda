// Command agenda plans and tracks work done by agents.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/anirudh-janga/agenda/internal/config"
)

const usage = `agenda plans and tracks work done by agents.

Usage:
  agenda [-config FILE] <command>

Commands:
  init      Write a config file with the defaults
  version   Print the version

The config file is $AGENDA_CONFIG, or ~/.config/agenda/config.toml.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "agenda:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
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

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
