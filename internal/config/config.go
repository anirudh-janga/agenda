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

// Config is the whole configuration file. A missing or empty file is valid:
// every setting has a working default, except that there are no agents to start.
type Config struct {
	Database Database `toml:"database"`
	Server   Server   `toml:"server"`
	TUI      TUI      `toml:"tui"`
	Launch   Launch   `toml:"launch"`
}

type Database struct {
	Path string `toml:"path"`
}

type Server struct {
	Addr  string `toml:"addr"`
	Token string `toml:"token"`
}

type TUI struct {
	Refresh    Duration `toml:"refresh"`
	Theme      string   `toml:"theme"`
	Animations bool     `toml:"animations"`
}

// Launch says how agents are started in terminal windows.
type Launch struct {
	// Agent is the one to start when none is named. It may be empty.
	Agent string `toml:"agent"`
	Max   int    `toml:"max"`
	// Terminal is "auto", "tmux" or "rex".
	Terminal string `toml:"terminal"`
	Tmux     string `toml:"tmux"`
	Rex      string `toml:"rex"`
	// Resume sends agents back to work once their usage limit resets.
	Resume bool `toml:"resume"`
	// Agents are the commands that start each agent, by its name.
	Agents map[string][]string `toml:"agents"`
	// Keys start one certain agent in the UI's start dialog. A key without an
	// agent does nothing.
	Keys map[string]string `toml:"keys"`
}

// Duration is a time.Duration written as "1s" or "500ms".
type Duration time.Duration

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	*d = Duration(v)
	return err
}

// Template is what `agenda init` writes. It spells out the defaults and
// sets up some well-known agents.
const Template = `# agenda configuration. Every setting is optional. These are the
# defaults, except that no agents are set up without [launch.agents].

[database]
# One SQLite file holds everything. "~" is your home directory.
path = "~/.local/share/agenda/agenda.db"

[server]
# Where the MCP server listens. Agents connect to http://<addr>/mcp
addr = "127.0.0.1:7777"
# When set, clients must send "Authorization: Bearer <token>".
# Required if addr is anything other than this machine.
token = ""

[tui]
# How often the terminal UI re-reads the database.
refresh = "1s"
# "auto" asks the terminal whether its background is light or dark. Set "light"
# or "dark" if yours does not answer.
theme = "auto"
# Move the marks of work that is under way. Turn off to keep the screen still.
animations = true

[launch]
# Which of the agents below "agenda start" and the UI open in a window by
# default.
agent = "claude"
# How many unfinished stories may have a window at once.
max = 4
# Which terminal opens agent windows: "auto" uses Rex inside Rex and tmux
# otherwise, or set "tmux" or "rex".
terminal = "auto"
# The tmux command. Give the full path if agenda cannot find it.
tmux = "tmux"
# The Rex CLI command. Give the full path if agenda cannot find it.
rex = "rex"
# When an agent has run into its usage limit, tell it to go on once the limit
# resets. When false, agenda only shows the limit.
resume = true

` + AgentSettings

// AgentSettings is the part of Template that sets up agents. Agenda knows no
// agents of its own, so a file without these settings needs them added.
const AgentSettings = `# The agents that agenda can start, and the command of each. "{prompt}" is where
# the instructions go. Change, add or remove any of them.
[launch.agents]
claude = ["claude", "{prompt}"]
agy = ["agy", "-i", "{prompt}"] # Antigravity
codex = ["codex", "{prompt}"]
opencode = ["opencode", "--prompt", "{prompt}"]

# Keys that start one certain agent in the dialog that "s" opens on a story or
# task in the UI.
[launch.keys]
c = "claude"
y = "agy"
X = "codex"
O = "opencode"
`

func defaults() Config {
	return Config{
		Database: Database{Path: "~/.local/share/agenda/agenda.db"},
		Server:   Server{Addr: "127.0.0.1:7777"},
		TUI:      TUI{Refresh: Duration(time.Second), Theme: "auto", Animations: true},
		Launch:   Launch{Max: 4, Terminal: "auto", Tmux: "tmux", Rex: "rex", Resume: true},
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
		// "agenda init" used to write these settings, so many files still have them.
		switch k.String() {
		case "scheduler", "scheduler.enabled", "scheduler.timezone":
			return true
		}
		return false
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
	if time.Duration(c.TUI.Refresh) < 100*time.Millisecond {
		return errors.New("tui.refresh: must be at least 100ms")
	}
	if c.Launch.Max < 1 {
		return errors.New("launch.max: must be at least 1")
	}
	if t := c.Launch.Terminal; t != "auto" && t != "tmux" && t != "rex" {
		return fmt.Errorf(`launch.terminal: %q is not "auto", "tmux" or "rex"`, t)
	}
	for name, command := range c.Launch.Agents {
		if len(command) == 0 || !slices.Contains(command, "{prompt}") {
			return fmt.Errorf(`launch.agents.%s: the command needs a "{prompt}" argument`, name)
		}
	}
	// Without any agents, a name left over in the file must not keep the server
	// and the UI from running. Starting an agent then says what is missing.
	known := func(name string) bool {
		return name == "" || len(c.Launch.Agents) == 0 || c.Launch.Agents[name] != nil
	}
	if !known(c.Launch.Agent) {
		return fmt.Errorf("launch.agent: %q is not in [launch.agents]", c.Launch.Agent)
	}
	for key, name := range c.Launch.Keys {
		if r := []rune(key); len(r) != 1 || !unicode.IsGraphic(r[0]) || unicode.IsSpace(r[0]) {
			return fmt.Errorf("launch.keys: %q is not a single character", key)
		}
		if !known(name) {
			return fmt.Errorf("launch.keys.%s: %q is not in [launch.agents]", key, name)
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
