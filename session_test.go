package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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
	start := func(args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"-config", filepath.Join(dir, "config.toml"), "start"}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+path)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	if out, err := start(); err == nil || !strings.Contains(out, "needs smug") {
		t.Errorf("without smug: %v\n%s", err, out)
	}
	fake := "#!/bin/sh\necho \"smug $*\"\nexit 3\n"
	if err := os.WriteFile(filepath.Join(path, "smug"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := start()
	if out != "smug start agenda --attach\n" {
		t.Errorf("ran %q", out)
	}
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 3 {
		t.Errorf("smug's exit code is lost: %v", err)
	}
	// Flags without a story are a mistake, not a request for the session.
	if out, err := start("-with", "claude"); err == nil || !strings.Contains(out, "say which story") {
		t.Errorf("flags only: %v\n%s", err, out)
	}
}
