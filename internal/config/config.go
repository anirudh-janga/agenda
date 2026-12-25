// Package config loads agenda's TOML configuration file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
)

// Config is the whole configuration file. Every field has a working default,
// so a missing or empty file is valid.
type Config struct {
	Database  Database  `toml:"database"`
	Server    Server    `toml:"server"`
	Scheduler Scheduler `toml:"scheduler"`
	TUI       TUI       `toml:"tui"`
	Launch    Launch    `toml:"launch"`
}

type Database struct {
	Path string `toml:"path"`
}

type Server struct {
	Addr  string `toml:"addr"`
	Token string `toml:"token"`
}

type Scheduler struct {
	Enabled  bool   `toml:"enabled"`
	Timezone string `toml:"timezone"`
}

type TUI struct {
	Refresh    Duration `toml:"refresh"`
	Theme      string   `toml:"theme"`
	Animations bool     `toml:"animations"`
}

// Launch says how agents are started in tmux windows.
type Launch struct {
	Agent string `toml:"agent"`
	Max   int    `toml:"max"`
	Tmux  string `toml:"tmux"`
	// Resume sends agents back to work once their usage limit resets.
	Resume bool `toml:"resume"`
	// Agents adds to or replaces the built-in commands.
	Agents map[string][]string `toml:"agents"`
	// Keys adds to or replaces the UI's keys that start one certain agent. A key
	// without an agent does nothing.
	Keys map[string]string `toml:"keys"`
}

// takenKeys are what the UI's plans screen already uses, besides named keys.
const takenKeys = "?dqkjhlgGECfapuvLRxso123456789"

// Duration is a time.Duration written as "1s" or "500ms".
type Duration time.Duration

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	*d = Duration(v)
	return err
}

// Template is what `agenda init` writes. It spells out the defaults.
const Template = `# agenda configuration. Every setting is optional; these are the defaults.

[database]
# One SQLite file holds everything. "~" is your home directory.
path = "~/.local/share/agenda/agenda.db"

[server]
# Where the MCP server listens. Agents connect to http://<addr>/mcp
addr = "127.0.0.1:7777"
# When set, clients must send "Authorization: Bearer <token>".
# Required if addr is anything other than this machine.
token = ""

[scheduler]
# Turn off to stop every routine from firing.
enabled = true
# Default time zone for new routines, such as "Europe/Paris".
# "Local" uses this machine's time zone.
timezone = "Local"

[tui]
# How often the terminal UI re-reads the database.
refresh = "1s"
# "auto" asks the terminal whether its background is light or dark. Set "light"
# or "dark" if yours does not answer.
theme = "auto"
# Move the marks of work that is under way. Turn off to keep the screen still.
animations = true

[launch]
# Which agent "agenda start" and the UI open in a tmux window by default:
# "claude", "agy" (Antigravity), "codex", or one that you add below.
agent = "claude"
# How many unfinished stories may have a window at once.
max = 4
# The tmux command. Give the full path if agenda cannot find it.
tmux = "tmux"
# When an agent has run into its usage limit, tell it to go on once the limit
# resets. When false, agenda only shows the limit.
resume = true

# Add an agent, or replace the command of a built-in one. "{prompt}" is where
# the instructions go.
# [launch.agents]
# claude = ["claude", "--permission-mode", "acceptEdits", "{prompt}"]
# opencode = ["opencode", "--prompt", "{prompt}"]

# Keys that start one certain agent on the selected story or task in the UI.
# Add your own, or set one to "" to turn it off.
# [launch.keys]
# c = "claude"
# y = "agy"
# X = "codex"
# O = "opencode"  # once it is among the agents
`

func defaults() Config {
	return Config{
		Database:  Database{Path: "~/.local/share/agenda/agenda.db"},
		Server:    Server{Addr: "127.0.0.1:7777"},
		Scheduler: Scheduler{Enabled: true, Timezone: "Local"},
		TUI:       TUI{Refresh: Duration(time.Second), Theme: "auto", Animations: true},
		Launch:    Launch{Agent: "claude", Max: 4, Tmux: "tmux", Resume: true},
	}
}

// DefaultPath is $AGENDA_CONFIG, or agenda/config.toml under the XDG config
// directory.
func DefaultPath() (string, error) {
	if p := os.Getenv("AGENDA_CONFIG"); p != "" {
		return p, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "agenda", "config.toml"), nil
	}
	return expandHome("~/.config/agenda/config.toml")
}

// Load reads and validates the file at path. A missing file yields defaults.
func Load(path string) (Config, error) {
	c := defaults()
	meta, err := toml.DecodeFile(path, &c)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	unknown := slices.DeleteFunc(meta.Undecoded(), func(k toml.Key) bool {
		// "agenda init" used to write this setting, so many files still have it.
		return k.String() == "launch.rex"
	})
	if len(unknown) > 0 {
		return c, fmt.Errorf("%s: unknown setting %q", path, unknown[0].String())
	}
	if c.Database.Path, err = expandHome(c.Database.Path); err != nil {
		return c, err
	}
	if !filepath.IsAbs(c.Database.Path) {
		// Relative to the file, not to wherever agenda was started: the TUI
		// and the server must always open the same database.
		abs, err := filepath.Abs(path)
		if err != nil {
			return c, err
		}
		c.Database.Path = filepath.Join(filepath.Dir(abs), c.Database.Path)
	}
	if err := c.validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c Config) validate() error {
	host, _, err := net.SplitHostPort(c.Server.Addr)
	if err != nil {
		return fmt.Errorf("server.addr: %w", err)
	}
	if c.Server.Token == "" && !isLoopback(host) {
		return fmt.Errorf("server.addr: %q is reachable from other machines, so server.token must be set", c.Server.Addr)
	}
	if _, err := time.LoadLocation(c.Scheduler.Timezone); err != nil {
		return fmt.Errorf("scheduler.timezone: %w", err)
	}
	if time.Duration(c.TUI.Refresh) < 100*time.Millisecond {
		return errors.New("tui.refresh: must be at least 100ms")
	}
	if c.Launch.Max < 1 {
		return errors.New("launch.max: must be at least 1")
	}
	for name, command := range c.Launch.Agents {
		if len(command) == 0 || !slices.Contains(command, "{prompt}") {
			return fmt.Errorf(`launch.agents.%s: the command needs a "{prompt}" argument`, name)
		}
	}
	for key := range c.Launch.Keys {
		if r := []rune(key); len(r) != 1 || !unicode.IsGraphic(r[0]) || unicode.IsSpace(r[0]) {
			return fmt.Errorf("launch.keys: %q is not a single character", key)
		}
		if strings.Contains(takenKeys, key) {
			return fmt.Errorf("launch.keys: %q already does something else in the UI", key)
		}
	}
	if t := c.TUI.Theme; t != "auto" && t != "light" && t != "dark" {
		return fmt.Errorf(`tui.theme: %q is not "auto", "light" or "dark"`, t)
	}
	return nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// Init writes the template to path. It reports false, changing nothing, when a
// file is already there.
func Init(path string) (created bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	// The file may come to hold a token, so only the owner can read it.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(Template)
	return true, errors.Join(err, f.Close())
}

func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, p[1:]), nil
}
