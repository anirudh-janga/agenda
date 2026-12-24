package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Brief is everything a worker needs to carry out one story. It assumes the
// worker knows nothing else about the plan.
type Brief struct {
	PlanID      int64       `json:"plan_id"`
	PlanTitle   string      `json:"plan_title"`
	PlanGoal    string      `json:"plan_goal"`
	PlanContext string      `json:"plan_context,omitempty"`
	PlanStatus  string      `json:"plan_status"`
	Repository  Repository  `json:"repository,omitzero"`
	WaveTitle   string      `json:"wave_title"`
	WaveGoal    string      `json:"wave_goal,omitempty"`
	Story       *Story      `json:"story"`
	Notes       []*Activity `json:"notes"`
	Activity    []*Activity `json:"recent_activity"`
	NextStep    string      `json:"next_step"`
}

// NoWorkError says why there is nothing to claim.
type NoWorkError struct{ Reason string }

func (e *NoWorkError) Error() string { return e.Reason }

// ClaimNext gives agent the next story it may work on. An agent that already
// has a story in progress gets that one back, so asking again after a crash is
// safe. A planID of 0 means any active plan.
func (s *Store) ClaimNext(ctx context.Context, agent string, planID int64) (*Brief, error) {
	var brief *Brief
	err := s.write(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRow(`SELECT s.id FROM stories s
			JOIN waves w ON w.id = s.wave_id
			JOIN plans p ON p.id = w.plan_id
			WHERE p.status = 'active' AND (?1 = 0 OR p.id = ?1)
			AND ((s.status = 'in_progress' AND s.assignee = ?2)
				OR (s.status = 'todo' AND NOT EXISTS (
					SELECT 1 FROM stories earlier JOIN waves ew ON ew.id = earlier.wave_id
					WHERE ew.plan_id = p.id AND ew.position < w.position
					AND earlier.status NOT IN ('done', 'cancelled'))
				AND NOT EXISTS (
					SELECT 1 FROM human_checks h JOIN waves hw ON hw.id = h.wave_id
					WHERE hw.plan_id = p.id AND hw.position < w.position AND h.status <> 'passed')))
			ORDER BY s.status = 'todo', p.id, w.position, s.position LIMIT 1`, planID, agent).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return whyNoWork(tx, planID)
		}
		if err != nil {
			return err
		}
		brief, err = s.claim(tx, agent, id, false)
		return err
	})
	return brief, err
}

func whyNoWork(tx *sql.Tx, planID int64) error {
	if planID != 0 {
		status, err := planStatus(tx, planID)
		if err != nil {
			return err
		}
		if status != PlanActive {
			return &NoWorkError{fmt.Sprintf("plan %d is %s, not active", planID, status)}
		}
	}
	var active int
	if err := tx.QueryRow("SELECT COUNT(*) FROM plans WHERE status = 'active'").Scan(&active); err != nil {
		return err
	}
	if active == 0 {
		return &NoWorkError{"no plan is active"}
	}
	return &NoWorkError{"every open story is taken, being verified or blocked; the next wave opens when they are done and the person has passed the human checks"}
}

// ClaimStory gives agent one particular story. takeOver allows it to be taken
// from another agent, for when that agent is gone.
func (s *Store) ClaimStory(ctx context.Context, agent string, storyID int64, takeOver bool) (brief *Brief, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		brief, err = s.claim(tx, agent, storyID, takeOver)
		return err
	})
	return brief, err
}

func (s *Store) claim(tx *sql.Tx, agent string, storyID int64, takeOver bool) (*Brief, error) {
	b, plan, err := loadBrief(tx, storyID)
	if err != nil {
		return nil, err
	}
	st := b.Story
	status := StoryInProgress
	switch {
	case st.Closed():
		return nil, fmt.Errorf("story %d is already %s", storyID, st.Status)
	case plan.Status != PlanActive:
		return nil, fmt.Errorf("plan %d is %s; it must be active before its stories can be claimed", plan.ID, plan.Status)
	case st.Status == StoryTodo:
		if cur := plan.CurrentWave(); !cur.has(storyID) && cur.Position < plan.waveOf(storyID).Position {
			return nil, fmt.Errorf("story %d is in a later wave; it opens when wave %d %q is finished", storyID, cur.Position, cur.Title)
		}
	case st.Status == StoryBlocked:
		// Claiming a blocked story means the obstacle is gone.
	case st.Assignee == agent:
		return b, askToIntroduce(tx, agent, b)
	case !takeOver:
		return nil, fmt.Errorf("story %d is %s by %s; take it over only if that agent is gone", storyID, st.Status, st.Assignee)
	case st.Status == StoryVerifying:
		status = StoryVerifying
	}
	if _, err := tx.Exec(`UPDATE stories SET status = ?, assignee = ?, blocked_reason = '',
		started_at = COALESCE(started_at, ?) WHERE id = ?`, status, agent, s.now().UnixMilli(), storyID); err != nil {
		return nil, err
	}
	text := "Claimed the story"
	if st.Assignee != "" && st.Assignee != agent {
		text += ", previously held by " + st.Assignee
	}
	if err := s.log(tx, plan.ID, storyID, agent, "story_claimed", text); err != nil {
		return nil, err
	}
	if st.Assignee != agent {
		if err := s.notify(tx, plan.ID, storyID, fmt.Sprintf("Story %d was taken over", storyID),
			fmt.Sprintf("%s now holds %q. Stop working on it.", agent, st.Title), st.Assignee); err != nil {
			return nil, err
		}
	}
	if b, _, err = loadBrief(tx, storyID); err != nil {
		return nil, err
	}
	return b, askToIntroduce(tx, agent, b)
}

// TaskUpdate changes one task. Empty fields are left alone.
type TaskUpdate struct {
	ID     int64  `json:"id"`
	Status string `json:"status,omitempty" jsonschema:"todo, doing, done or skipped"`
	Note   string `json:"note,omitempty" jsonschema:"what was done or learned"`
}

// UpdateTasks changes and adds tasks on a story the agent holds.
func (s *Store) UpdateTasks(ctx context.Context, agent string, storyID int64, updates []TaskUpdate, add []NewTask) (*Brief, error) {
	if len(updates)+len(add) == 0 {
		return nil, errors.New("give at least one task to update or add")
	}
	if err := validateTasks(add); err != nil {
		return nil, err
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if err := b.heldBy(agent); err != nil {
			return err
		}
		for _, u := range updates {
			switch u.Status {
			case "", TaskTodo, TaskDoing, TaskDone, TaskSkipped:
			default:
				return fmt.Errorf("task %d: status must be todo, doing, done or skipped, not %q", u.ID, u.Status)
			}
			var title string
			err := tx.QueryRow(`UPDATE tasks SET status = COALESCE(NULLIF(?, ''), status), note = COALESCE(NULLIF(?, ''), note),
				updated_by = ?, updated_at = ?
				WHERE id = ? AND story_id = ? RETURNING title`, u.Status, u.Note, agent, s.now().UnixMilli(), u.ID, storyID).Scan(&title)
			if err != nil {
				return notFound(err, fmt.Sprintf("task on story %d with ID", storyID), u.ID)
			}
			if u.Status != "" {
				if err := s.log(tx, b.PlanID, storyID, agent, "task_"+u.Status, title); err != nil {
					return err
				}
			}
		}
		for _, t := range add {
			if err := s.log(tx, b.PlanID, storyID, agent, "task_added", t.Title); err != nil {
				return err
			}
		}
		return insertTasks(tx, storyID, add)
	})
}

// CheckResult is the outcome of testing one check.
type CheckResult struct {
	ID       int64  `json:"id"`
	Passed   bool   `json:"passed"`
	Evidence string `json:"evidence" jsonschema:"what was observed: a command and its output, a link, a measurement, the user's words"`
}

// RecordChecks stores the results of acceptance criteria and post-success
// checks. When the last post-success check passes the story is done; if any
// check fails while verifying, the story goes back to being in progress.
func (s *Store) RecordChecks(ctx context.Context, agent string, storyID int64, results []CheckResult) (*Brief, error) {
	if len(results) == 0 {
		return nil, errors.New("give at least one result")
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if err := b.heldBy(agent); err != nil {
			return err
		}
		failed := false
		for _, r := range results {
			if err := required(fmt.Sprintf("evidence for check %d", r.ID), &r.Evidence); err != nil {
				return err
			}
			status := CheckPassed
			if !r.Passed {
				status, failed = CheckFailed, true
			}
			var kind, text string
			err := tx.QueryRow(`UPDATE checks SET status = ?, evidence = ?, checked_by = ?, checked_at = ?
				WHERE id = ? AND story_id = ? RETURNING kind, text`,
				status, r.Evidence, agent, s.now().UnixMilli(), r.ID, storyID).Scan(&kind, &text)
			if err != nil {
				return notFound(err, fmt.Sprintf("check on story %d with ID", storyID), r.ID)
			}
			if kind == PostSuccess && b.Story.Status != StoryVerifying {
				return fmt.Errorf("check %d is a post-success check; complete the story first, then test it in the real world", r.ID)
			}
			if err := s.log(tx, b.PlanID, storyID, agent, "check_"+status, text+": "+r.Evidence); err != nil {
				return err
			}
		}
		if failed && b.Story.Status == StoryVerifying {
			if _, err := tx.Exec("UPDATE stories SET status = 'in_progress' WHERE id = ?", storyID); err != nil {
				return err
			}
			return s.log(tx, b.PlanID, storyID, agent, "story_reopened", "A check failed, so the story is in progress again")
		}
		return nil
	})
}

// CompleteStory declares the work finished. It is refused, listing what is
// missing, unless every task is settled and every acceptance criterion passed.
// The story is then verified against its post-success checks.
func (s *Store) CompleteStory(ctx context.Context, agent string, storyID int64, summary string) (*Brief, error) {
	if err := required("summary", &summary); err != nil {
		return nil, err
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if err := b.heldBy(agent); err != nil {
			return err
		}
		if missing := b.Story.missing(); len(missing) > 0 {
			return fmt.Errorf("story %d is not finished:\n- %s", storyID, strings.Join(missing, "\n- "))
		}
		if _, err := tx.Exec("UPDATE stories SET status = 'verifying', summary = ? WHERE id = ?", summary, storyID); err != nil {
			return err
		}
		return s.log(tx, b.PlanID, storyID, agent, "story_verifying", summary)
	})
}

// BlockStory records why the agent cannot go on.
func (s *Store) BlockStory(ctx context.Context, agent string, storyID int64, reason string) (*Brief, error) {
	if err := required("reason", &reason); err != nil {
		return nil, err
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if err := b.heldBy(agent); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE stories SET status = 'blocked', blocked_reason = ? WHERE id = ?", reason, storyID); err != nil {
			return err
		}
		var planner string
		if err := tx.QueryRow("SELECT created_by FROM plans WHERE id = ?", b.PlanID).Scan(&planner); err != nil {
			return err
		}
		return errors.Join(
			s.log(tx, b.PlanID, storyID, agent, "story_blocked", reason),
			// From the agent rather than agenda, so that a reply reaches it.
			s.tell(tx, agent, b.PlanID, storyID, fmt.Sprintf("Story %d is blocked", storyID),
				fmt.Sprintf("I cannot go on with %q:\n%s", b.Story.Title, reason), User, planner))
	})
}

// ReleaseStory puts a story back for anyone to claim. An agent can release what
// it holds; anyone can release a blocked story.
func (s *Store) ReleaseStory(ctx context.Context, actor string, storyID int64, reason string) (*Brief, error) {
	if err := required("reason", &reason); err != nil {
		return nil, err
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if b.Story.Status != StoryBlocked {
			if err := b.heldBy(actor); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE stories SET status = 'todo', assignee = '', blocked_reason = '' WHERE id = ?", storyID); err != nil {
			return err
		}
		if err := s.notifyHolder(tx, actor, b, "released", reason); err != nil {
			return err
		}
		return s.log(tx, b.PlanID, storyID, actor, "story_released", reason)
	})
}

// CancelStory drops a story that is no longer worth doing.
func (s *Store) CancelStory(ctx context.Context, actor string, storyID int64, reason string) (*Brief, error) {
	if err := required("reason", &reason); err != nil {
		return nil, err
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if err := refuseUnderReview(tx, b.PlanID); err != nil {
			return err
		}
		if err := s.notifyHolder(tx, actor, b, "cancelled", reason); err != nil {
			return err
		}
		return s.closeStory(tx, actor, b, StoryCancelled, reason)
	})
}

// notifyHolder tells the agent holding a story what somebody else did to it.
func (s *Store) notifyHolder(tx *sql.Tx, actor string, b *Brief, what, reason string) error {
	if b.Story.Assignee == actor {
		return nil
	}
	return s.notify(tx, b.PlanID, b.Story.ID, fmt.Sprintf("Story %d was %s", b.Story.ID, what),
		fmt.Sprintf("%s %s %q:\n%s", actor, what, b.Story.Title, reason), b.Story.Assignee)
}

// StoryEdit changes a story's definition. Nil and empty fields are left alone.
type StoryEdit struct {
	Title          *string   `json:"title,omitempty"`
	Goal           *string   `json:"goal,omitempty"`
	Details        *string   `json:"details,omitempty" jsonschema:"replaces the existing details"`
	AddAcceptance  []string  `json:"add_acceptance_criteria,omitempty"`
	AddPostSuccess []string  `json:"add_post_success_checks,omitempty"`
	AddTasks       []NewTask `json:"add_tasks,omitempty"`
}

// EditStory refines a story that is not finished. Checks can be added but not
// removed, so the bar cannot be lowered along the way.
func (s *Store) EditStory(ctx context.Context, actor string, storyID int64, e StoryEdit) (*Brief, error) {
	var changed []string
	for _, f := range []struct {
		name  string
		value *string
	}{{"title", e.Title}, {"goal", e.Goal}, {"details", e.Details}} {
		if f.value != nil {
			if err := required(f.name, f.value); err != nil {
				return nil, err
			}
			changed = append(changed, f.name)
		}
	}
	if err := errors.Join(
		requiredAll("add_acceptance_criteria entry", e.AddAcceptance),
		requiredAll("add_post_success_checks entry", e.AddPostSuccess),
		validateTasks(e.AddTasks)); err != nil {
		return nil, err
	}
	if len(e.AddAcceptance)+len(e.AddPostSuccess) > 0 {
		changed = append(changed, "checks")
	}
	if len(e.AddTasks) > 0 {
		changed = append(changed, "tasks")
	}
	if len(changed) == 0 {
		return nil, errors.New("nothing to change")
	}
	return s.changeStory(ctx, storyID, func(tx *sql.Tx, b *Brief) error {
		if err := refuseUnderReview(tx, b.PlanID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE stories SET title = COALESCE(?, title), goal = COALESCE(?, goal),
			details = COALESCE(?, details) WHERE id = ?`, e.Title, e.Goal, e.Details, storyID); err != nil {
			return err
		}
		if err := errors.Join(
			insertChecks(tx, storyID, Acceptance, e.AddAcceptance),
			insertChecks(tx, storyID, PostSuccess, e.AddPostSuccess),
			insertTasks(tx, storyID, e.AddTasks)); err != nil {
			return err
		}
		return s.log(tx, b.PlanID, storyID, actor, "story_edited", "Changed "+strings.Join(changed, ", "))
	})
}

// AddNote records progress, a decision or something learned. Notes are how
// work is handed over between agents that never meet. Give a story, or a plan
// with a storyID of 0.
func (s *Store) AddNote(ctx context.Context, actor string, planID, storyID int64, text string) error {
	if err := required("text", &text); err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if storyID != 0 {
			var err error
			if planID, err = planOfStory(tx, storyID); err != nil {
				return err
			}
		} else if _, err := planStatus(tx, planID); err != nil {
			return err
		}
		return errors.Join(s.touchPlan(tx, planID), s.log(tx, planID, storyID, actor, "note", text))
	})
}

// Brief returns a story with its surroundings, without claiming it.
func (s *Store) Brief(ctx context.Context, storyID int64) (b *Brief, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		b, _, err = loadBrief(tx, storyID)
		return err
	})
	return b, err
}

// changeStory runs fn on an open story in a live plan. Afterwards it finishes
// the story if that was the last thing it was waiting for.
func (s *Store) changeStory(ctx context.Context, storyID int64, fn func(*sql.Tx, *Brief) error) (*Brief, error) {
	var b *Brief
	err := s.write(ctx, func(tx *sql.Tx) (err error) {
		if b, _, err = loadBrief(tx, storyID); err != nil {
			return err
		}
		if b.Story.Closed() {
			return fmt.Errorf("story %d is already %s; add a new story to continue the work", storyID, b.Story.Status)
		}
		if b.PlanStatus == PlanArchived {
			return fmt.Errorf("plan %d is archived", b.PlanID)
		}
		if err := errors.Join(fn(tx, b), s.touchPlan(tx, b.PlanID)); err != nil {
			return err
		}
		if b, _, err = loadBrief(tx, storyID); err != nil {
			return err
		}
		if b.Story.Status == StoryVerifying && len(b.Story.missing())+len(b.Story.unverified()) == 0 {
			if err := s.closeStory(tx, b.Story.Assignee, b, StoryDone, "Every check passed"); err != nil {
				return err
			}
			b, _, err = loadBrief(tx, storyID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// closeStory finishes or cancels a story, and with it the wave and the plan
// when nothing else is left in them.
func (s *Store) closeStory(tx *sql.Tx, actor string, b *Brief, status, text string) error {
	if _, err := tx.Exec("UPDATE stories SET status = ?, blocked_reason = '', completed_at = ? WHERE id = ?",
		status, s.now().UnixMilli(), b.Story.ID); err != nil {
		return err
	}
	if err := s.log(tx, b.PlanID, b.Story.ID, actor, "story_"+status, text); err != nil {
		return err
	}
	plan, err := loadPlan(tx, b.PlanID)
	if err != nil {
		return err
	}
	return s.advance(tx, plan, plan.waveOf(b.Story.ID))
}

// advance does what follows when something in a wave was finished: ask the
// person to check it, open the next wave, or finish the plan.
func (s *Store) advance(tx *sql.Tx, plan *Plan, from *Wave) error {
	next := plan.CurrentWave()
	if next == nil {
		return errors.Join(
			s.setPlanStatus(tx, plan.ID, System, PlanDone),
			s.notify(tx, plan.ID, 0, fmt.Sprintf("Plan %d is done", plan.ID),
				fmt.Sprintf("Every story in %q is finished.", plan.Title), User, plan.CreatedBy))
	}
	if next.Position >= from.Position && plan.State(next) == WaveValidating {
		return s.askPerson(tx, plan, next)
	}
	if next.Position > from.Position {
		if err := s.log(tx, plan.ID, 0, System, "wave_opened", fmt.Sprintf("Wave %d %q is open", next.Position, next.Title)); err != nil {
			return err
		}
		if plan.Status == PlanActive {
			return s.announceWave(tx, plan.ID, false)
		}
	}
	return nil
}

// heldBy checks that agent is the one working on the story.
func (b *Brief) heldBy(agent string) error {
	st := b.Story
	if st.Status != StoryInProgress && st.Status != StoryVerifying {
		return fmt.Errorf("story %d is %s; claim it first", st.ID, st.Status)
	}
	if st.Assignee != agent {
		return fmt.Errorf("story %d is held by %s, not %s", st.ID, st.Assignee, agent)
	}
	return nil
}

// missing lists what stands between the story and verification.
func (st *Story) missing() (list []string) {
	for _, t := range st.Tasks {
		if t.Status != TaskDone && t.Status != TaskSkipped {
			list = append(list, fmt.Sprintf("task %d is %s: %s", t.ID, t.Status, t.Title))
		}
	}
	return append(list, notPassed("acceptance criterion", st.Acceptance)...)
}

// unverified lists the post-success checks that have not passed.
func (st *Story) unverified() []string { return notPassed("post-success check", st.PostSuccess) }

func notPassed(what string, checks []*Check) (list []string) {
	for _, c := range checks {
		if c.Status != CheckPassed {
			list = append(list, fmt.Sprintf("%s %d is %s: %s", what, c.ID, c.Status, c.Text))
		}
	}
	return list
}

func (w *Wave) has(storyID int64) bool {
	for _, s := range w.Stories {
		if s.ID == storyID {
			return true
		}
	}
	return false
}

func (p *Plan) waveOf(storyID int64) *Wave {
	for _, w := range p.Waves {
		if w.has(storyID) {
			return w
		}
	}
	return nil
}

func planOfStory(tx *sql.Tx, storyID int64) (planID int64, err error) {
	err = tx.QueryRow("SELECT w.plan_id FROM stories s JOIN waves w ON w.id = s.wave_id WHERE s.id = ?", storyID).Scan(&planID)
	return planID, notFound(err, "story", storyID)
}

func loadBrief(tx *sql.Tx, storyID int64) (*Brief, *Plan, error) {
	planID, err := planOfStory(tx, storyID)
	if err != nil {
		return nil, nil, err
	}
	p, err := loadPlan(tx, planID)
	if err != nil {
		return nil, nil, err
	}
	w := p.waveOf(storyID)
	b := &Brief{
		PlanID: p.ID, PlanTitle: p.Title, PlanGoal: p.Goal, PlanContext: p.Context, PlanStatus: p.Status, Repository: p.Repository,
		WaveTitle: w.Title, WaveGoal: w.Goal,
	}
	for _, st := range w.Stories {
		if st.ID == storyID {
			b.Story = st
		}
	}
	b.NextStep = nextStep(b.Story)
	// Notes come from the whole plan: what one worker learns, the next needs.
	if b.Notes, err = loadActivity(tx, "kind = 'note' AND plan_id = ?", planID, 20); err != nil {
		return nil, nil, err
	}
	b.Activity, err = loadActivity(tx, "kind <> 'note' AND story_id = ?", storyID, 20)
	return b, p, err
}

func nextStep(st *Story) string {
	switch st.Status {
	case StoryTodo:
		return "Claim the story to start."
	case StoryBlocked:
		return "Once the obstacle is gone, claim the story to continue."
	case StoryInProgress:
		if missing := st.missing(); len(missing) > 0 {
			return "Finish the tasks and record evidence for each acceptance criterion. Still open:\n- " + strings.Join(missing, "\n- ")
		}
		return "Everything is in place. Complete the story with a summary."
	case StoryVerifying:
		return "Test the result in the real world and record each remaining check:\n- " +
			strings.Join(append(st.missing(), st.unverified()...), "\n- ")
	}
	return "Nothing. Claim the next story."
}
