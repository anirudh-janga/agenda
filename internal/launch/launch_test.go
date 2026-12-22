package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
)

type fixture struct {
	*Launcher
	t     *testing.T
	store *core.Store
	plan  *core.Plan
	dir   string // the stand-in's state
}

func setup(t *testing.T, stories ...string) fixture {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FAKE_REX", dir)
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
	rex, err := filepath.Abs("testdata/rex")
	if err != nil {
		t.Fatal(err)
	}
	// "true" stands in for the agents: it is installed, and never really run.
	l := New(store, config.Launch{Agent: "claude", Max: 2, Rex: rex, Resume: true, Agents: map[string][]string{
		"claude": {"true", "{prompt}"}, "codex": {"true", "--flag", "{prompt}"}, "missing": {"no-such-program", "{prompt}"}}})
	return fixture{l, t, store, plan, dir}
}

func (f fixture) show(screen string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "screen"), []byte(screen), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) story(i int) *core.Story {
	f.t.Helper()
	_, st, err := f.store.PlanOf(f.t.Context(), f.plan.Waves[0].Stories[i].ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func (f fixture) start(i int, agent string) (*core.Window, error) {
	return f.Start(f.t.Context(), Request{Actor: core.User, StoryID: f.story(i).ID, Agent: agent, Folder: f.dir})
}

func (f fixture) calls() string {
	b, _ := os.ReadFile(filepath.Join(f.dir, "calls"))
	return string(b)
}

func (f fixture) sync() {
	f.t.Helper()
	if err := f.Sync(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("got error %v, want it to mention %q", err, part)
	}
}

func TestOneSessionPerPlanAndOneWindowPerStory(t *testing.T) {
	f := setup(t, "first", "second", "third")
	a, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.start(1, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if a.Session != b.Session || a.Tab == b.Tab || a.Block == b.Block {
		t.Errorf("windows %+v and %+v", a, b)
	}
	if st := f.story(1); st.Assignee != b.Agent || st.Status != core.StoryInProgress {
		t.Errorf("story is %s, held by %q", st.Status, st.Assignee)
	}
	for _, want := range []string{"agenda: Build it", "◐ first 0/2", "-- true You are claude-1,", "--focus=false", "-- true --flag You are codex-2,"} {
		if !strings.Contains(f.calls(), want) {
			t.Errorf("Rex was not called with %q:\n%s", want, f.calls())
		}
	}

	_, err = f.start(1, "claude")
	wantErr(t, err, "already has a window")
	_, err = f.start(2, "")
	wantErr(t, err, "launch.max")
	if st := f.story(2); st.Status != core.StoryTodo {
		t.Errorf("a refused story is %s", st.Status)
	}
}

func TestTheFolderIsRemembered(t *testing.T) {
	f := setup(t, "first", "second")
	r := Request{Actor: core.User, StoryID: f.story(0).ID}
	_, err := f.Start(t.Context(), r)
	wantErr(t, err, "which folder")
	r.Folder = filepath.Join(f.dir, "nowhere")
	_, err = f.Start(t.Context(), r)
	wantErr(t, err, "no such file")
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Start(t.Context(), Request{Actor: core.User, StoryID: f.story(1).ID}); err != nil {
		t.Error(err)
	}
}

func TestAFailedStartFreesTheStory(t *testing.T) {
	f := setup(t, "first")
	_, err := f.start(0, "missing")
	wantErr(t, err, "not installed")
	_, err = f.start(0, "nobody")
	wantErr(t, err, "choose from antigravity, claude, codex, missing, opencode")
	if err := os.WriteFile(filepath.Join(f.dir, "down"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = f.start(0, "")
	wantErr(t, err, "could not be reached")
	if st := f.story(0); st.Status != core.StoryTodo || st.Assignee != "" {
		t.Errorf("story is %s, held by %q", st.Status, st.Assignee)
	}
	if err := os.Remove(filepath.Join(f.dir, "down")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start(0, ""); err != nil {
		t.Error(err)
	}
}

func TestSyncFollowsTheStoryAndTheWindow(t *testing.T) {
	f := setup(t, "first")
	w, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	st := f.story(0)
	if _, err := f.store.UpdateTasks(t.Context(), w.Agent, st.ID, []core.TaskUpdate{{ID: st.Tasks[0].ID, Status: core.TaskDone}}, nil); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.sync()
	if n := strings.Count(f.calls(), "window rename --session="+w.Session+" "+w.Tab+" ◐ first 1/2"); n != 1 {
		t.Errorf("renamed %d times, want once:\n%s", n, f.calls())
	}

	// A server that is down says nothing about its windows.
	down := filepath.Join(f.dir, "down")
	if err := os.WriteFile(down, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantErr(t, f.Sync(t.Context()), "could not be reached")
	if open, _ := f.store.Windows(t.Context()); len(open) != 1 {
		t.Error("the window counts as closed while Rex is down")
	}
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(f.dir, "blocks"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.sync()
	in, err := f.store.Inbox(t.Context(), core.User, 0)
	if err != nil || len(in) != 1 || in[0].Subject != "Story 1 lost its agent" {
		t.Errorf("unexpected messages %+v, %v", in, err)
	}
	// Another agent can pick it up, in a new session because the old one is gone.
	b, err := f.start(0, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if b.Session == w.Session || f.story(0).Assignee != "codex-1" {
		t.Errorf("window %+v, story held by %s", b, f.story(0).Assignee)
	}
}

func TestAWindowThatClosedUnseenDoesNotHoldTheStory(t *testing.T) {
	f := setup(t, "first")
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	// Rex stops its server once the last window is closed.
	for _, name := range []string{"blocks", "stopped"} {
		if err := os.WriteFile(filepath.Join(f.dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.start(0, "codex"); err != nil {
		t.Error(err)
	}
}

func TestAHalfOpenedSessionIsClosed(t *testing.T) {
	f := setup(t, "first")
	if err := os.WriteFile(filepath.Join(f.dir, "broken"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.start(0, "")
	wantErr(t, err, "broken")
	if b, _ := os.ReadFile(filepath.Join(f.dir, "blocks")); len(b) != 0 {
		t.Errorf("still open: %s", b)
	}
	if st := f.story(0); st.Status != core.StoryTodo {
		t.Errorf("story is %s", st.Status)
	}
}
