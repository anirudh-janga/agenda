package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
)

func setupRex(t *testing.T, stories ...string) fixture {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FAKE_REX", dir)
	t.Setenv("FAKE_TMUX", dir)
	t.Setenv("TMUX", "")
	t.Setenv("REX_BLOCK", "")
	store, err := core.Open(t.Context(), filepath.Join(dir, "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	w := core.NewWave{Title: "One"}
	for _, s := range stories {
		w.Stories = append(w.Stories, core.NewStory{Title: s, Goal: "g", Details: "d", Acceptance: []string{"a"},
			PostSuccess: []string{"p"}, Tasks: []core.NewTask{{Title: "t1"}, {Title: "t2"}}})
	}
	plan, err := store.CreatePlan(t.Context(), "planner", core.NewPlan{Title: "Build it", Goal: "g", Activate: true, Waves: []core.NewWave{w}})
	if err != nil {
		t.Fatal(err)
	}
	rexCmd, err := filepath.Abs("testdata/rex")
	if err != nil {
		t.Fatal(err)
	}
	tmuxCmd, err := filepath.Abs("testdata/tmux")
	if err != nil {
		t.Fatal(err)
	}
	l := New(store, config.Launch{
		Agent: "claude", Max: 3, Terminal: "rex", Tmux: tmuxCmd, Rex: rexCmd, Resume: true,
		Agents: map[string][]string{"claude": {"true", "{prompt}"}, "codex": {"true", "--flag", "{prompt}"}},
	})
	return fixture{l, t, store, plan, dir}
}

func TestTerminalSelection(t *testing.T) {
	cases := []struct {
		setting  string
		rexBlock string
		tmuxEnv  string
		want     string
	}{
		{"auto", "", "", core.TerminalTmux},
		{"auto", "", "/tmp/tmux,1,0", core.TerminalTmux},
		{"auto", "block:1", "", core.TerminalRex},
		{"auto", "block:1", "/tmp/tmux,1,0", core.TerminalRex},
		{"tmux", "block:1", "", core.TerminalTmux},
		{"rex", "", "/tmp/tmux,1,0", core.TerminalRex},
	}
	for _, c := range cases {
		t.Setenv("REX_BLOCK", c.rexBlock)
		t.Setenv("TMUX", c.tmuxEnv)
		l := New(nil, config.Launch{Terminal: c.setting})
		if got := l.Terminal(); got != c.want {
			t.Errorf("terminal=%q REX_BLOCK=%q TMUX=%q: got %q, want %q", c.setting, c.rexBlock, c.tmuxEnv, got, c.want)
		}
	}
}

func TestRexOneSessionPerPlanAndSync(t *testing.T) {
	f := setupRex(t, "first", "second")
	a, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.start(1, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if a.Terminal != core.TerminalRex || b.Terminal != core.TerminalRex {
		t.Fatalf("terminals: %q and %q", a.Terminal, b.Terminal)
	}
	if a.Session != b.Session || a.Tab == b.Tab || a.Block == b.Block {
		t.Errorf("windows %+v and %+v", a, b)
	}
	for _, want := range []string{"new --json", "--window=● first 0/2 agenda: Build it", "run --json --focus=false --session=" + a.Session, "window rename --session=" + a.Session} {
		if !strings.Contains(f.calls(), want) {
			t.Errorf("rex was not called with %q:\n%s", want, f.calls())
		}
	}

	// Completing a task renames the Rex window once.
	st := f.story(0)
	if _, err := f.store.UpdateTasks(t.Context(), a.Agent, st.ID, []core.TaskUpdate{{ID: st.Tasks[0].ID, Status: core.TaskDone}}, nil); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.sync()
	if n := strings.Count(f.calls(), "window rename --session="+a.Session+" "+a.Tab+" ● first 1/2"); n != 1 {
		t.Errorf("renamed %d times, want once:\n%s", n, f.calls())
	}

	// Show focuses the Rex window and asks the app to select it.
	attach, err := f.Show(t.Context(), a)
	if err != nil || attach != nil {
		t.Fatalf("Show: attach=%v err=%v", attach, err)
	}
	for _, want := range []string{"window focus --session=" + a.Session + " " + a.Tab, "do session.select session_id=" + a.Session + " window_id=" + a.Tab} {
		if !strings.Contains(f.calls(), want) {
			t.Errorf("rex was not called with %q:\n%s", want, f.calls())
		}
	}

	// A down Rex server does not mark windows closed.
	down := filepath.Join(f.dir, "down")
	if err := os.WriteFile(down, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantErr(t, f.Sync(t.Context()), "could not be reached")
	if open, _ := f.store.Windows(t.Context()); len(open) != 2 {
		t.Error("windows counted as closed while Rex was down")
	}
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}

	// Removing all blocks closes the windows and marks stories as agent gone.
	if err := os.WriteFile(filepath.Join(f.dir, "blocks"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = f.Show(t.Context(), a)
	wantErr(t, err, "is closed")
	f.sync()
	if !f.story(0).AgentGone || !f.story(1).AgentGone {
		t.Error("stories do not report agent gone after Rex windows closed")
	}
}

func TestRexResumesAfterUsageLimit(t *testing.T) {
	f := setupRex(t, "first")
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	f.now = func() time.Time { return now }

	w, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	f.show("You've hit your 5h limit · resets 3:10pm\nWait here, then continue automatically")
	f.sync()
	now = now.Add(lookEvery)
	f.sync()
	open, _ := f.store.Windows(t.Context())
	if len(open) != 1 || open[0].LimitedUntil.IsZero() {
		t.Fatalf("limit not recorded: %+v", open)
	}
	now = open[0].LimitedUntil.Add(time.Second)
	f.sync()
	for _, want := range []string{"send-key --session=" + w.Session + " --block=" + w.Block + " Escape", "send --submit --session=" + w.Session + " --block=" + w.Block} {
		if !strings.Contains(f.calls(), want) {
			t.Errorf("rex was not called with %q:\n%s", want, f.calls())
		}
	}
}

func TestMixedTmuxAndRexWindowsSync(t *testing.T) {
	f := setupRex(t, "first", "second")
	wRex, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	// Switch launcher to tmux and open a second story in tmux.
	f.terminal = core.TerminalTmux
	wTmux, err := f.start(1, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if wRex.Terminal != core.TerminalRex || wTmux.Terminal != core.TerminalTmux {
		t.Fatalf("terminals: rex=%q tmux=%q", wRex.Terminal, wTmux.Terminal)
	}
	f.sync()
	if open, _ := f.store.Windows(t.Context()); len(open) != 2 {
		t.Fatalf("expected 2 open windows, got %d", len(open))
	}
	// Close only the Rex window; tmux window stays open.
	if err := os.WriteFile(filepath.Join(f.dir, "blocks"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.sync()
	open, _ := f.store.Windows(t.Context())
	if len(open) != 1 || open[0].ID != wTmux.ID {
		t.Errorf("expected only tmux window open, got %+v", open)
	}
}
