package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitRegistersMCPInUserScope(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	logDir := filepath.Join(dir, "logs")
	for _, d := range []string{binDir, logDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
	t.Setenv("LOGDIR", logDir)

	fake := func(name, script string) {
		t.Helper()
		path := filepath.Join(binDir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	record := func(name string) {
		t.Helper()
		fake(name, `printf '%s\n' "$@" >> "$LOGDIR/`+name+`.log"`+"\n")
	}
	readLog := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(logDir, name+".log"))
		if err != nil {
			t.Fatalf("reading %s log: %v", name, err)
		}
		return string(b)
	}

	// 1. With no agent CLIs on PATH, init still writes the config and succeeds.
	cfg := filepath.Join(dir, "empty", "config.toml")
	var out bytes.Buffer
	if err := initConfig(t.Context(), cfg, &out); err != nil {
		t.Fatalf("init with empty PATH: %v", err)
	}
	if !strings.Contains(out.String(), "Wrote "+cfg) || strings.Contains(out.String(), "Added MCP") {
		t.Errorf("unexpected output with empty PATH:\n%s", out.String())
	}

	// 2. With all built-in agent CLIs installed, each gets the user-scope add call.
	for _, cmd := range []string{"agy", "claude", "codex", "opencode"} {
		record(cmd)
	}
	cfg = filepath.Join(dir, "all", "config.toml")
	out.Reset()
	if err := initConfig(t.Context(), cfg, &out); err != nil {
		t.Fatalf("init with all agents: %v", err)
	}
	wantArgs := map[string]string{
		"agy":      "mcp\nadd\n--type\nhttp\nagenda\nhttp://127.0.0.1:7777/mcp\n",
		"claude":   "mcp\nadd\n--scope\nuser\n--transport\nhttp\nagenda\nhttp://127.0.0.1:7777/mcp\n",
		"codex":    "mcp\nadd\nagenda\n--url\nhttp://127.0.0.1:7777/mcp\n",
		"opencode": "mcp\nadd\nagenda\n--global\n--url\nhttp://127.0.0.1:7777/mcp\n",
	}
	for cmd, want := range wantArgs {
		if got := readLog(cmd); got != want {
			t.Errorf("%s args:\ngot:  %q\nwant: %q", cmd, got, want)
		}
	}
	for _, name := range []string{"antigravity", "claude", "codex", "opencode"} {
		if !strings.Contains(out.String(), "Added MCP server to "+name+"\n") {
			t.Errorf("output missing %s:\n%s", name, out.String())
		}
	}

	// 3. With a custom address and token, headers are passed and codex gets a note.
	for _, cmd := range []string{"agy", "claude", "codex", "opencode"} {
		_ = os.Remove(filepath.Join(logDir, cmd+".log"))
	}
	tokenCfg := filepath.Join(dir, "token", "config.toml")
	if err := os.MkdirAll(filepath.Dir(tokenCfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenCfg, []byte("[server]\naddr = \"127.0.0.1:8888\"\ntoken = \"secret\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := initConfig(t.Context(), tokenCfg, &out); err != nil {
		t.Fatalf("init with token: %v", err)
	}
	wantTokenArgs := map[string]string{
		"agy":      "mcp\nadd\n--type\nhttp\n--header\nAuthorization: Bearer secret\nagenda\nhttp://127.0.0.1:8888/mcp\n",
		"claude":   "mcp\nadd\n--scope\nuser\n--transport\nhttp\nagenda\nhttp://127.0.0.1:8888/mcp\n--header\nAuthorization: Bearer secret\n",
		"codex":    "mcp\nadd\nagenda\n--url\nhttp://127.0.0.1:8888/mcp\n",
		"opencode": "mcp\nadd\nagenda\n--global\n--url\nhttp://127.0.0.1:8888/mcp\n--header\nAuthorization=Bearer secret\n",
	}
	for cmd, want := range wantTokenArgs {
		if got := readLog(cmd); got != want {
			t.Errorf("%s token args:\ngot:  %q\nwant: %q", cmd, got, want)
		}
	}
	if !strings.Contains(out.String(), "Added MCP server to codex (set bearer_token_env_var") {
		t.Errorf("expected codex token note in output:\n%s", out.String())
	}
}

func TestInitUpdatesExistingClaudeMCP(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(dir, "exists")
	if err := os.WriteFile(stateFile, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	callsFile := filepath.Join(dir, "calls")
	t.Setenv("PATH", binDir)
	t.Setenv("STATE", stateFile)
	t.Setenv("CALLS", callsFile)

	script := `#!/bin/sh
echo "$*" >> "$CALLS"
if [ "$2" = "add" ] && [ -f "$STATE" ]; then
  echo "MCP server agenda already exists in user config" >&2
  exit 1
fi
if [ "$2" = "remove" ]; then
  /bin/rm -f "$STATE"
  exit 0
fi
`
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	var out bytes.Buffer
	if err := initConfig(t.Context(), cfg, &out); err != nil {
		t.Fatalf("init with existing claude MCP: %v", err)
	}
	if !strings.Contains(out.String(), "Added MCP server to claude\n") {
		t.Errorf("unexpected output:\n%s", out.String())
	}
	got, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"mcp add --scope user --transport http agenda http://127.0.0.1:7777/mcp",
		"mcp remove --scope user agenda",
		"mcp add --scope user --transport http agenda http://127.0.0.1:7777/mcp",
	}, "\n") + "\n"
	if string(got) != want {
		t.Errorf("claude calls:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestInitReportsFailureWithoutStoppingOthers(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte("#!/bin/sh\necho boom >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := initConfig(t.Context(), filepath.Join(dir, "config.toml"), &out)
	if err == nil || !strings.Contains(err.Error(), "claude") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want claude error with boom, got: %v", err)
	}
	if !strings.Contains(out.String(), "Added MCP server to antigravity\n") {
		t.Errorf("expected antigravity to succeed despite claude failing:\n%s", out.String())
	}
}
