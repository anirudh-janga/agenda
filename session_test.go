package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSmugFile(t *testing.T) {
	root := `/it's $HOME "here"`
	content, err := smugFile(root, "/bin/agenda", "-config", root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "$") {
		t.Errorf("smug would expand variables in %s", content)
	}
	var got struct {
		Session, Root string
		Windows       []struct{ Commands []string }
	}
	if err := json.Unmarshal(content, &got); err != nil {
		t.Fatal(err)
	}
	if got.Session != "agenda" || got.Root != root || len(got.Windows) != 1 || len(got.Windows[0].Commands) != 1 {
		t.Fatalf("got %+v", got)
	}
	out, err := exec.Command("sh", "-c", "printf '%s\\n' "+got.Windows[0].Commands[0]).Output()
	if want := "/bin/agenda\n-config\n" + root + "\n"; err != nil || string(out) != want {
		t.Errorf("the shell reads %q, want %q (%v)", out, want, err)
	}
}

func TestStartWithoutAStoryOpensTheSession(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agenda")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	path, work, temp := filepath.Join(dir, "path"), filepath.Join(dir, "work"), filepath.Join(dir, "temp")
	for _, d := range []string{path, work, temp} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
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
		cmd.Dir = work
		cmd.Env = append(slices.Clone(env), "PATH="+path, "TMPDIR="+temp, "OUT="+dir)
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
	fake("smug", "echo broken; exit 1\n")
	fails("broken", "/tmp/tmux,1,0")
	// No session: smug gets a file for this folder, and then tmux opens it.
	fake("tmux", "[ \"$1\" != has-session ] && echo \"tmux $*\"\n")
	fake("smug", "echo \"$1 $2 $4\" > \"$OUT/args\"\n/bin/cp \"$3\" \"$OUT/smug.yml\"\n")
	if out, err := start("/tmp/tmux,1,0"); err != nil || out != "tmux switch-client -t =agenda\n" {
		t.Errorf("no session: %v, %q", err, out)
	}
	if args, err := os.ReadFile(filepath.Join(dir, "args")); err != nil || string(args) != "start --file --detach\n" {
		t.Errorf("smug got %q, %v", args, err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "smug.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Root string }
	if err := json.Unmarshal(content, &file); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Stat(file.Root); err != nil {
		t.Error(err)
	} else if want, err := os.Stat(work); err != nil || !os.SameFile(got, want) {
		t.Errorf("the session is in %s, want %s", file.Root, work)
	}
	if !strings.Contains(string(content), filepath.Join(dir, "config.toml")) {
		t.Errorf("the session does not use the same config: %s", content)
	}
	if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
		t.Errorf("temporary files are left: %v, %v", left, err)
	}
	// Existing session: smug stays out of it.
	fake("smug", "echo called\nexit 1\n")
	fake("tmux", "[ \"$1\" = has-session ] || echo \"tmux $*\"\n")
	if out, err := start("/tmp/tmux,1,0"); err != nil || out != "tmux switch-client -t =agenda\n" {
		t.Errorf("existing session: %v, %q", err, out)
	}
	// Flags without a story are a mistake, not a request for the session.
	fails("say what to start", "", "-with", "claude")
}
