package core

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

// activePlan returns a store with twoWaves in it.
func activePlan(t *testing.T) (*Store, *Plan) {
	s := newStore(t)
	return s, must[*Plan](t)(s.CreatePlan(t.Context(), "planner", twoWaves()))
}

// finish takes a claimed story all the way to done.
func finish(t *testing.T, s *Store, agent string, st *Story) *Brief {
	t.Helper()
	ctx := t.Context()
	var tasks []TaskUpdate
	for _, task := range st.Tasks {
		tasks = append(tasks, TaskUpdate{ID: task.ID, Status: TaskDone})
	}
	must[*Brief](t)(s.UpdateTasks(ctx, agent, st.ID, tasks, nil))
	must[*Brief](t)(s.RecordChecks(ctx, agent, st.ID, []CheckResult{{st.Acceptance[0].ID, true, "saw it"}}))
	b := must[*Brief](t)(s.CompleteStory(ctx, agent, st.ID, "did it"))
	if b.Story.Status != StoryVerifying {
		t.Fatalf("status %q after completing, want verifying", b.Story.Status)
	}
	return must[*Brief](t)(s.RecordChecks(ctx, agent, st.ID, []CheckResult{{st.PostSuccess[0].ID, true, "tried it"}}))
}

func TestPlanFromClaimToDone(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()
	for i, want := range []string{"a", "b", "c"} {
		b := must[*Brief](t)(s.ClaimNext(ctx, "w", 0))
		if b.Story.Title != want || b.PlanContext != "shared" || b.Story.Details == "" {
			t.Fatalf("claim %d: unexpected brief %+v", i, b)
		}
		if b = finish(t, s, "w", b.Story); b.Story.Status != StoryDone || b.Story.CompletedAt.IsZero() {
			t.Fatalf("story %s is %s", want, b.Story.Status)
		}
	}
	p = must[*Plan](t)(s.Plan(ctx, p.ID))
	if p.Status != PlanDone {
		t.Errorf("plan is %s, want done", p.Status)
	}
	var kinds []string
	for _, a := range must[[]*Activity](t)(s.PlanActivity(ctx, p.ID, 100)) {
		if a.Actor == System {
			kinds = append(kinds, a.Kind)
		}
	}
	if fmt.Sprint(kinds) != "[plan_done wave_opened]" {
		t.Errorf("system activity %v", kinds)
	}

	// More work reopens a finished plan.
	p = must[*Plan](t)(s.AddStories(ctx, "planner", p.Waves[1].ID, []NewStory{story("d")}))
	if b := must[*Brief](t)(s.ClaimNext(ctx, "w", 0)); p.Status != PlanActive || b.Story.Title != "d" {
		t.Errorf("plan %s, claimed %s", p.Status, b.Story.Title)
	}
}

func TestConcurrentClaimsNeverCollide(t *testing.T) {
	s := newStore(t)
	n := twoWaves()
	n.Waves[0].Stories = nil
	for i := range 10 {
		n.Waves[0].Stories = append(n.Waves[0].Stories, story(fmt.Sprint(i)))
	}
	must[*Plan](t)(s.CreatePlan(t.Context(), "planner", n))

	var wg sync.WaitGroup
	var mu sync.Mutex
	owner := map[int64]string{}
	noWork := 0
	for i := range 14 {
		agent := fmt.Sprintf("w%d", i)
		wg.Go(func() {
			b, err := s.ClaimNext(t.Context(), agent, 0)
			mu.Lock()
			defer mu.Unlock()
			var none *NoWorkError
			switch {
			case errors.As(err, &none):
				noWork++
			case err != nil:
				t.Error(err)
			case owner[b.Story.ID] != "":
				t.Errorf("story %d went to %s and %s", b.Story.ID, owner[b.Story.ID], agent)
			default:
				owner[b.Story.ID] = agent
			}
		})
	}
	wg.Wait()
	if len(owner) != 10 || noWork != 4 {
		t.Errorf("%d claimed, %d without work", len(owner), noWork)
	}
}

func TestOnlyOpenWavesOfActivePlansCanBeClaimed(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()
	_, err := s.ClaimStory(ctx, "w", p.Waves[1].Stories[0].ID, false)
	wantErr(t, err, `opens when wave 1 "One" is finished`)

	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanPaused))
	_, err = s.ClaimStory(ctx, "w", p.Waves[0].Stories[0].ID, false)
	wantErr(t, err, "is paused")
	_, err = s.ClaimNext(ctx, "w", 0)
	wantErr(t, err, "no plan is active")
	_, err = s.ClaimNext(ctx, "w", p.ID)
	wantErr(t, err, "is paused, not active")
}

func TestCompletionNeedsEverything(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	st := must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story

	_, err := s.CompleteStory(ctx, "w", st.ID, "done, honest")
	wantErr(t, err, fmt.Sprintf("task %d is todo: first", st.Tasks[0].ID))
	wantErr(t, err, fmt.Sprintf("acceptance criterion %d is pending: it works", st.Acceptance[0].ID))

	_, err = s.RecordChecks(ctx, "w", st.ID, []CheckResult{{st.Acceptance[0].ID, true, " "}})
	wantErr(t, err, "evidence")
	_, err = s.RecordChecks(ctx, "w", st.ID, []CheckResult{{st.PostSuccess[0].ID, true, "sure"}})
	wantErr(t, err, "complete the story first")
	if b := must[*Brief](t)(s.Brief(ctx, st.ID)); b.Story.PostSuccess[0].Status != CheckPending {
		t.Error("a refused result was stored")
	}
	_, err = s.RecordChecks(ctx, "other", st.ID, []CheckResult{{st.Acceptance[0].ID, true, "x"}})
	wantErr(t, err, "held by w, not other")
	_, err = s.RecordChecks(ctx, "w", st.ID, []CheckResult{{9999, true, "x"}})
	wantErr(t, err, "9999")
	_, err = s.UpdateTasks(ctx, "w", st.ID, []TaskUpdate{{ID: st.Tasks[0].ID, Status: "finished"}}, nil)
	wantErr(t, err, "status must be")
}

func TestFailedPostSuccessCheckReopensStory(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	st := must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story
	must[*Brief](t)(s.UpdateTasks(ctx, "w", st.ID, []TaskUpdate{{ID: st.Tasks[0].ID, Status: TaskDone}, {ID: st.Tasks[1].ID, Status: TaskSkipped}}, nil))
	must[*Brief](t)(s.RecordChecks(ctx, "w", st.ID, []CheckResult{{st.Acceptance[0].ID, true, "ok"}}))
	must[*Brief](t)(s.CompleteStory(ctx, "w", st.ID, "v1"))
	b := must[*Brief](t)(s.RecordChecks(ctx, "w", st.ID, []CheckResult{{st.PostSuccess[0].ID, false, "broke"}}))
	if b.Story.Status != StoryInProgress {
		t.Fatalf("status %q, want in_progress", b.Story.Status)
	}
	must[*Brief](t)(s.CompleteStory(ctx, "w", st.ID, "v2"))
	b = must[*Brief](t)(s.RecordChecks(ctx, "w", st.ID, []CheckResult{{st.PostSuccess[0].ID, true, "fixed"}}))
	if b.Story.Status != StoryDone || b.Story.Summary != "v2" {
		t.Errorf("unexpected story %+v", b.Story)
	}
	_, err := s.EditStory(ctx, "w", st.ID, StoryEdit{AddAcceptance: []string{"more"}})
	wantErr(t, err, "already done")
}

func TestBlockReleaseTakeOverCancel(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	a := must[*Brief](t)(s.ClaimNext(ctx, "w1", 0)).Story
	if again := must[*Brief](t)(s.ClaimNext(ctx, "w1", 0)); again.Story.ID != a.ID {
		t.Error("asking again gave a different story")
	}
	_, err := s.ClaimStory(ctx, "w2", a.ID, false)
	wantErr(t, err, "in_progress by w1")
	if b := must[*Brief](t)(s.ClaimStory(ctx, "w2", a.ID, true)); b.Story.Assignee != "w2" {
		t.Error("take over did not change the assignee")
	}
	must[*Brief](t)(s.BlockStory(ctx, "w2", a.ID, "need a key"))
	if b := must[*Brief](t)(s.ClaimNext(ctx, "w1", 0)); b.Story.Title != "b" {
		t.Errorf("claimed %s, want b: blocked stories are not handed out", b.Story.Title)
	}
	must[*Brief](t)(s.ReleaseStory(ctx, User, a.ID, "here is the key"))
	_, err = s.ReleaseStory(ctx, User, a.ID, "again")
	wantErr(t, err, "is todo")
	b := must[*Brief](t)(s.CancelStory(ctx, User, a.ID, "not needed"))
	if b.Story.Status != StoryCancelled || b.PlanStatus != PlanActive {
		t.Errorf("unexpected %+v", b)
	}
}

func TestEditAndNotesReachTheNextWorker(t *testing.T) {
	s, p := activePlan(t)
	ctx := t.Context()
	id := p.Waves[0].Stories[0].ID
	details := "new way"
	must[*Brief](t)(s.EditStory(ctx, "planner", id, StoryEdit{Details: &details, AddAcceptance: []string{"fast"}, AddTasks: []NewTask{{Title: "third"}}}))
	if err := s.AddNote(ctx, "w0", 0, id, "the API is slow"); err != nil {
		t.Fatal(err)
	}
	b := must[*Brief](t)(s.ClaimNext(ctx, "w", 0))
	if b.Story.Goal != "goal of a" || b.Story.Details != details || len(b.Story.Acceptance) != 2 || len(b.Story.Tasks) != 3 {
		t.Errorf("unexpected story %+v", b.Story)
	}
	if b = must[*Brief](t)(s.ClaimNext(ctx, "w2", 0)); b.Story.ID == id || b.Notes[0].Text != "the API is slow" {
		t.Errorf("a note on one story should reach workers on the others: %+v", b.Notes)
	}
	_, err := s.EditStory(ctx, "planner", id, StoryEdit{})
	wantErr(t, err, "nothing to change")
	wantErr(t, s.AddNote(ctx, "w", 42, 0, "x"), "no plan 42")
}
