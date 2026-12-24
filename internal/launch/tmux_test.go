package launch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anirudh-janga/agenda/internal/core"
)

// TestRealTmux checks what the stand-in only assumes, against a server of its
// own.
func TestRealTmux(t *testing.T) {
	path, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "tm") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", dir)
	folder := filepath.Join(dir, "a #{pid} b")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	tm := tmux(path)
	t.Cleanup(func() { _, _ = tm.run(context.Background(), "", "kill-server") })

	eventually := func(what string, ok func() bool) {
		t.Helper()
		for range 100 {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("never happened: %s", what)
	}
	// The agent shows its argument and its folder, then repeats what it is told.
	script := `printf '<%s>\n' "$1"; pwd; while read -r line; do echo "got $line"; done`
	a := &core.Window{Agent: "claude-1", Label: "● one #(touch evil) 0/2"}
	if err := tm.open(t.Context(), "plan-1", a, folder, []string{"sh", "-c", script, "sh", "$HOME; #{pid};"}); err != nil {
		if strings.Contains(err.Error(), "Operation not permitted") {
			t.Skip("tmux may not create a socket here: ", err)
		}
		t.Fatal(err)
	}
	screen := func(w *core.Window) string {
		t.Helper()
		s, err := tm.capture(t.Context(), w)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	eventually("the agent starts with its prompt, in its folder", func() bool {
		s := screen(a)
		return strings.Contains(s, "<$HOME; #{pid};>") && strings.Contains(s, "a #{pid} b")
	})

	b := &core.Window{Agent: "codex-2", Label: "two"}
	if err := tm.open(t.Context(), "plan-1", b, folder, []string{"sleep", "60"}); err != nil {
		t.Fatal(err)
	}
	if a.Session != b.Session || a.Tab == b.Tab || a.Block == b.Block {
		t.Errorf("windows %+v and %+v", a, b)
	}
	names := func() string {
		t.Helper()
		s, err := tm.run(t.Context(), a.Session, "list-windows", "-a", "-F", "#{session_name} #{window_name} #{window_active}")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got, want := names(), "plan-1 ● one (touch evil) 0/2 1\nplan-1 two 0\n"; got != want {
		t.Errorf("got windows %q, want %q", got, want)
	}
	if err := tm.rename(t.Context(), b, "✓ two"); err != nil {
		t.Fatal(err)
	}
	attach, err := tm.show(t.Context(), b)
	if err != nil || attach == nil {
		t.Fatal(attach, err)
	}
	if got := names(); !strings.Contains(got, "plan-1 ✓ two 1") {
		t.Errorf("the window was not renamed and selected: %q", got)
	}

	// Text arrives even while the person scrolls back.
	if _, err := tm.run(t.Context(), a.Session, "copy-mode", "-t", pane(a)); err != nil {
		t.Fatal(err)
	}
	if err := tm.submit(t.Context(), a, "go on;"); err != nil {
		t.Fatal(err)
	}
	eventually("the text is submitted", func() bool { return strings.Contains(screen(a), "got go on;") })

	// From inside, a window goes to the same session unless another is named.
	t.Setenv("TMUX", a.Session+",1,0")
	t.Setenv("TMUX_PANE", pane(a))
	c := &core.Window{Agent: "agy-3", Label: "three"}
	if err := tm.open(t.Context(), "", c, folder, []string{"sleep", "60"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !strings.Contains(got, "plan-1 three 0") {
		t.Errorf("the window is not in the session of agenda, behind the others: %q", got)
	}
	d := &core.Window{Agent: "claude-4", Label: "four"}
	if err := tm.open(t.Context(), "plan-9", d, folder, []string{"sleep", "60"}); err != nil {
		t.Fatal(err)
	}
	if got := names(); d.Session != a.Session || !strings.Contains(got, "plan-9 four 1") {
		t.Errorf("the window is not in a session of its own on the same server: %+v, %q", d, got)
	}

	live, err := tm.panes(t.Context(), a.Session)
	if err != nil || !live[a.Block] || !live[b.Block] {
		t.Errorf("live: %v, %v", live, err)
	}
	for _, w := range []*core.Window{a, b, c, d} {
		if _, err := tm.run(t.Context(), w.Session, "kill-pane", "-t", pane(w)); err != nil {
			t.Fatal(err)
		}
	}
	eventually("a server without windows has none", func() bool {
		live, err := tm.panes(t.Context(), a.Session)
		return err == nil && len(live) == 0
	})
	if live, err := tm.panes(t.Context(), filepath.Join(dir, "none")); err != nil || len(live) != 0 {
		t.Errorf("a socket that does not exist: %v, %v", live, err)
	}
}
