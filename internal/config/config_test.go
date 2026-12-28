package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTemplateMatchesDefaults(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	fromTemplate, err := Load(write(t, Template))
	if err != nil {
		t.Fatal(err)
	}
	fromNothing, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if l := fromNothing.Launch; l.Agent != "" || l.Agents != nil || l.Keys != nil {
		t.Errorf("agents without a file: %+v", l)
	}
	// Agents come only from the file.
	fromTemplate.Launch.Agent, fromTemplate.Launch.Agents, fromTemplate.Launch.Keys = "", nil, nil
	if !reflect.DeepEqual(fromTemplate, fromNothing) {
		t.Errorf("template %+v\ndefaults %+v", fromTemplate, fromNothing)
	}
	if want := "/home/someone/.local/share/agenda/agenda.db"; fromNothing.Database.Path != want {
		t.Errorf("database path %q, want %q", fromNothing.Database.Path, want)
	}
}

func TestInitNeverOverwrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new", "config.toml")
	if created, err := Init(p); err != nil || !created {
		t.Fatalf("first init: created=%v err=%v", created, err)
	}
	if err := os.WriteFile(p, []byte("# mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if created, err := Init(p); err != nil || created {
		t.Fatalf("second init: created=%v err=%v", created, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "# mine" {
		t.Errorf("file was overwritten: %q", b)
	}
}

func TestInvalidConfigNamesTheSetting(t *testing.T) {
	for body, want := range map[string]string{
		"[server]\nprot = 1":              "server.prot",
		"[server]\naddr = \"nope\"":       "server.addr",
		"[server]\naddr = \"0.0.0.0:1\"":  "server.token",
		"[server]\naddr = \":7777\"":      "server.token",
		"[tui]\nrefresh = \"1ms\"":        "tui.refresh",
		"[tui]\nrefresh = \"soon\"":       "tui.refresh",
		"[tui]\ntheme = \"beige\"":        "tui.theme",
		"[launch]\nmax = 0":               "launch.max",
		"[launch]\nterminal = \"screen\"": "launch.terminal",
		"[launch.agents]\nx = [\"x\"]":    "launch.agents.x",
		"[launch.keys]\nf5 = \"claude\"":  "launch.keys",
		"[launch]\nagent = \"y\"\n[launch.agents]\nx = [\"x\", \"{prompt}\"]":  "launch.agent:",
		"[launch.agents]\nx = [\"x\", \"{prompt}\"]\n[launch.keys]\na = \"y\"": "launch.keys.a:",
	} {
		_, err := Load(write(t, body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got error %v, want it to mention %s", body, err, want)
		}
	}
}

// Files from before agents were set up in them name a default agent only.
func TestAFileWithoutAgentsStillLoads(t *testing.T) {
	old := "[launch]\nagent = \"claude\"\n[launch.keys]\nz = \"claude\"\n"
	c, err := Load(write(t, old))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Launch.Agents) != 0 {
		t.Errorf("agents from nowhere: %v", c.Launch.Agents)
	}
	// Adding what "agenda agents" shows repairs it.
	c, err = Load(write(t, "[launch]\nagent = \"claude\"\n\n"+AgentSettings))
	if err != nil || c.Launch.Agents["claude"] == nil || c.Launch.Keys["c"] != "claude" {
		t.Errorf("with the settings added: %+v, %v", c.Launch, err)
	}
}

func TestRetiredSettingsAreIgnored(t *testing.T) {
	if _, err := Load(write(t, "[scheduler]\nenabled = true\ntimezone = \"Local\"\n")); err != nil {
		t.Error(err)
	}
}

func TestRexSettingsLoad(t *testing.T) {
	c, err := Load(write(t, "[launch]\nterminal = \"rex\"\nrex = \"/opt/rex\""))
	if err != nil {
		t.Fatal(err)
	}
	if c.Launch.Terminal != "rex" || c.Launch.Rex != "/opt/rex" {
		t.Errorf("got %+v", c.Launch)
	}
}

func TestRemoteAddressAllowedWithToken(t *testing.T) {
	if _, err := Load(write(t, "[server]\naddr = \"0.0.0.0:7777\"\ntoken = \"x\"")); err != nil {
		t.Fatal(err)
	}
}

func TestRelativeDatabasePathIsRelativeToFile(t *testing.T) {
	p := write(t, "[database]\npath = \"a.db\"")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(p), "a.db"); c.Database.Path != want {
		t.Errorf("got %q, want %q", c.Database.Path, want)
	}
}
