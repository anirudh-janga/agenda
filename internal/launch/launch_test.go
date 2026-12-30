package launch

import (
	"errors"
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
	command, err := filepath.Abs("testdata/tmux")
	if err != nil {
		t.Fatal(err)
	}
	// "true" stands in for the agents: it is installed, and never really run.
	l := New(store, config.Launch{Agent: "claude", Max: 2, Tmux: command, Resume: true, Agents: map[string][]string{
		"claude": {"true", "{prompt}"}, "codex": {"true", "--flag", "{prompt}"}, "missing": {"no-such-program", "{prompt}"}}})
	return fixture{l, t, store, plan, dir}
}

func TestOnlyConfiguredAgentsExist(t *testing.T) {
	f := setup(t, "first")
	var names []string
	for _, a := range f.Agents() {
		names = append(names, a.Name)
	}
	if got := strings.Join(names, " "); got != "claude codex missing" {
		t.Errorf("agents: %s", got)
	}

	f.Launcher = New(f.store, config.Launch{Agent: "claude", Max: 2, Tmux: "true", Keys: map[string]string{"c": "claude"}})
	if len(f.Agents()) != 0 || len(f.Keys) != 0 {
		t.Errorf("without settings: agents %v, keys %v", f.Agents(), f.Keys)
	}
	if _, err := f.start(0, ""); !errors.Is(err, ErrNoAgents) {
		t.Errorf("start without agents: %v", err)
	}

	f.Launcher = New(f.store, config.Launch{Max: 2, Tmux: "true", Agents: map[string][]string{"x": {"true", "{prompt}"}}})
	if _, err := f.start(0, ""); err == nil || !strings.Contains(err.Error(), "launch.agent") {
		t.Errorf("start without a default: %v", err)
	}
	if st := f.story(0); st.Assignee != "" {
		t.Errorf("a refused start claimed the story for %s", st.Assignee)
	}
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
	return first(f.Start(f.t.Context(), Request{Actor: core.User, Targets: f.targets(Story, f.story(i).ID), Agents: []string{agent}, Folder: f.dir}))
}

func first(windows []*core.Window, err error) (*core.Window, error) {
	if len(windows) == 0 {
		return nil, err
	}
	return windows[0], err
}

func (f fixture) targets(kind Kind, id int64) []Target {
	f.t.Helper()
	plan, err := f.store.Plan(f.t.Context(), f.plan.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	targets, err := Targets([]*core.Plan{plan}, kind, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return targets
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
	for _, want := range []string{"new-session -d", "-s plan-1", "-n ● first 0/2", "-- true You are claude-1,", "new-window -d -t =plan-1:", "-- true --flag You are codex-2,"} {
		if !strings.Contains(f.calls(), want) {
			t.Errorf("tmux was not called with %q:\n%s", want, f.calls())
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
	r := Request{Actor: core.User, Targets: f.targets(Story, f.story(0).ID)}
	_, err := f.Start(t.Context(), r)
	wantErr(t, err, "which folder")
	r.Folder = filepath.Join(f.dir, "nowhere")
	_, err = f.Start(t.Context(), r)
	wantErr(t, err, "no such file")
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Start(t.Context(), Request{Actor: core.User, Targets: f.targets(Story, f.story(1).ID)}); err != nil {
		t.Error(err)
	}
}

func TestAFailedStartFreesTheStory(t *testing.T) {
	f := setup(t, "first")
	_, err := f.start(0, "missing")
	wantErr(t, err, "not installed")
	_, err = f.start(0, "nobody")
	wantErr(t, err, "choose from claude, codex, missing")
	if err := os.WriteFile(filepath.Join(f.dir, "down"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = f.start(0, "")
	wantErr(t, err, "Permission denied")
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
	if n := strings.Count(f.calls(), "rename-window -t %1 ● first 1/2"); n != 1 {
		t.Errorf("renamed %d times, want once:\n%s", n, f.calls())
	}

	// A server that is down says nothing about its windows.
	down := filepath.Join(f.dir, "down")
	if err := os.WriteFile(down, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantErr(t, f.Sync(t.Context()), "Permission denied")
	if open, _ := f.store.Windows(t.Context()); len(open) != 1 {
		t.Error("the window counts as closed while tmux is down")
	}
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(f.dir, "panes"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.sync()
	if !f.story(0).AgentGone {
		t.Error("the story does not say that its agent is gone")
	}
	// Another agent can pick it up.
	b, err := f.start(0, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if b.Block == w.Block || f.story(0).Assignee != "codex-1" || f.story(0).AgentGone {
		t.Errorf("window %+v, story held by %s", b, f.story(0).Assignee)
	}
}

func TestAWindowThatClosedUnseenDoesNotHoldTheStory(t *testing.T) {
	f := setup(t, "first")
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "panes"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start(0, "codex"); err != nil {
		t.Error(err)
	}
}

func TestAnotherServersPaneIsNotOurs(t *testing.T) {
	f := setup(t, "first")
	w, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	// After a restart, the same ID belongs to something else.
	if err := os.WriteFile(filepath.Join(f.dir, "started"), []byte("200\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = f.Show(t.Context(), w)
	wantErr(t, err, "is closed")
	f.sync()
	if open, _ := f.store.Windows(t.Context()); len(open) != 0 {
		t.Errorf("still open: %+v", open[0])
	}
}

func TestInTmuxAgentsJoinTheSession(t *testing.T) {
	f := setup(t, "first")
	t.Setenv("TMUX", f.dir+",1,0")
	t.Setenv("TMUX_PANE", "%own")
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(); !strings.Contains(calls, "new-window -d -t $own:") || strings.Contains(calls, "new-session") {
		t.Errorf("not in the session of agenda:\n%s", calls)
	}
}

func TestInTmuxThePlanCanHaveItsOwnSession(t *testing.T) {
	f := setup(t, "first", "second")
	t.Setenv("TMUX", f.dir+",1,0")
	t.Setenv("TMUX_PANE", "%own")
	if _, err := f.Start(t.Context(), Request{Actor: core.User, Targets: f.targets(Plan, f.plan.ID), Folder: f.dir, OwnSession: true}); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	for _, want := range []string{"-s plan-1", "new-window -d -t =plan-1:"} {
		if !strings.Contains(calls, want) {
			t.Errorf("tmux was not called with %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "$own") {
		t.Errorf("a window went to the session of agenda:\n%s", calls)
	}
}

func TestShowSwitchesOrAttaches(t *testing.T) {
	f := setup(t, "first")
	w, err := f.start(0, "")
	if err != nil {
		t.Fatal(err)
	}
	attach, err := f.Show(t.Context(), w)
	if err != nil || attach == nil || !strings.HasSuffix(strings.Join(attach.Args, " "), "-S "+f.dir+" attach-session -t %1") {
		t.Errorf("got %v, %v", attach, err)
	}
	t.Setenv("TMUX", f.dir+",1,0")
	attach, err = f.Show(t.Context(), w)
	if err != nil || attach != nil || !strings.Contains(f.calls(), "switch-client -t %1") {
		t.Errorf("got %v, %v:\n%s", attach, err, f.calls())
	}
}

func TestAPlanStartsEveryReadyStory(t *testing.T) {
	f := setup(t, "first", "second", "third")
	f.max = 3
	for _, kind := range []Kind{Plan, Wave} {
		if n := len(f.targets(kind, 1)); n != 3 {
			t.Errorf("%s: %d targets, want 3", kind, n)
		}
	}
	windows, err := f.Start(t.Context(), Request{Actor: core.User, Targets: f.targets(Plan, f.plan.ID),
		Agents: []string{"claude", " codex"}, Fallback: f.dir})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, w := range windows {
		names = append(names, w.Agent)
	}
	if got := strings.Join(names, " "); got != "claude-1 codex-2 claude-3" {
		t.Errorf("started %s", got)
	}
}

func TestATaskIsStartedAlone(t *testing.T) {
	f := setup(t, "first")
	task := f.story(0).Tasks[1]
	w, err := first(f.Start(t.Context(), Request{Actor: core.User, Targets: f.targets(Task, task.ID), Folder: f.dir}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Do only task 2 of the story", "call release_story"} {
		if !strings.Contains(f.calls(), want) {
			t.Errorf("the agent was not told %q:\n%s", want, f.calls())
		}
	}
	if strings.Contains(f.calls(), "all the way to done") {
		t.Error("the agent was told to finish the story")
	}
	if _, err := f.store.UpdateTasks(t.Context(), w.Agent, f.story(0).ID, []core.TaskUpdate{{ID: task.ID, Status: core.TaskDone}}, nil); err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.Plan(t.Context(), f.plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Targets([]*core.Plan{plan}, Task, task.ID)
	wantErr(t, err, "already done")
}

func TestWhatCannotBeStarted(t *testing.T) {
	story := func(id int64, status string) *core.Story { return &core.Story{ID: id, Status: status} }
	plans := []*core.Plan{
		{ID: 1, Status: core.PlanDraft, Waves: []*core.Wave{{ID: 1, Stories: []*core.Story{story(1, core.StoryTodo)}}}},
		{ID: 2, Status: core.PlanActive, Waves: []*core.Wave{
			{ID: 2, Stories: []*core.Story{story(2, core.StoryDone)}},
			{ID: 3, Stories: []*core.Story{story(3, core.StoryBlocked)}},
			{ID: 4, Stories: []*core.Story{story(4, core.StoryTodo)}}}},
	}
	for _, c := range []struct {
		kind Kind
		id   int64
		want string
	}{
		{Plan, 1, "draft"}, {Wave, 1, "draft"}, {Wave, 2, "finished"}, {Wave, 3, "no story here is ready"},
		{Plan, 2, "no story here is ready"}, {Wave, 4, "locked"}, {Task, 9, "no task with ID 9"},
	} {
		_, err := Targets(plans, c.kind, c.id)
		wantErr(t, err, c.want)
	}
}

func TestTitlesCannotRunCommands(t *testing.T) {
	f := setup(t, "#(touch evil) #[fg=red]")
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.calls(), "#(touch") {
		t.Errorf("tmux would expand the title:\n%s", f.calls())
	}
}
