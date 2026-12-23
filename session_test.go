package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSessionCommand(t *testing.T) {
	for _, c := range []struct {
		exists, inTmux bool
		want           string
	}{
		{false, false, "smug start agenda --attach"},
		{false, true, "smug start agenda --attach"},
		{true, false, "tmux attach-session -t =agenda"},
		{true, true, "tmux switch-client -t =agenda"},
	} {
		if got := strings.Join(sessionCommand(c.exists, c.inTmux), " "); got != c.want {
			t.Errorf("exists %v, in tmux %v: got %q, want %q", c.exists, c.inTmux, got, c.want)
		}
	}
}

func TestStartWithoutAStoryOpensTheSession(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agenda")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	path := filepath.Join(dir, "path")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	fake := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "TMUX") })
	start := func(tmux string, args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"-config", filepath.Join(dir, "config.toml"), "start"}, args...)...)
		cmd.Env = append(slices.Clone(env), "PATH="+path)
		if tmux != "" {
			cmd.Env = append(cmd.Env, "TMUX="+tmux)
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	fails := func(want, tmux string, args ...string) {
		t.Helper()
		if out, err := start(tmux, args...); err == nil || !strings.Contains(out, want) {
			t.Errorf("want an error with %q, got %v\n%s", want, err, out)
		}
	}

	fails("needs a terminal", "")
	fails("needs tmux", "/tmp/tmux,1,0")
	fake("tmux", "exit 1\n") // no session
	fails("needs smug", "/tmp/tmux,1,0")
	fake("smug", "echo \"smug $*\"\n")
	if out, err := start("/tmp/tmux,1,0"); err != nil || out != "smug start agenda --attach\n" {
		t.Errorf("no session: %v, %q", err, out)
	}
	fake("tmux", "[ \"$1\" = has-session ] || echo \"tmux $*\"\n")
	if out, err := start("/tmp/tmux,1,0"); err != nil || out != "tmux switch-client -t =agenda\n" {
		t.Errorf("existing session: %v, %q", err, out)
	}
	// Flags without a story are a mistake, not a request for the session.
	fails("say which story", "", "-with", "claude")
}
