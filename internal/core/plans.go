package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Plan statuses.
const (
	PlanDraft    = "draft"
	PlanActive   = "active"
	PlanPaused   = "paused"
	PlanDone     = "done"
	PlanArchived = "archived"
)

// Story statuses.
const (
	StoryTodo       = "todo"
	StoryInProgress = "in_progress"
	StoryBlocked    = "blocked"
	StoryVerifying  = "verifying"
	StoryDone       = "done"
	StoryCancelled  = "cancelled"
)

// Check kinds and statuses.
const (
	Acceptance  = "acceptance"
	PostSuccess = "post_success"

	CheckPending = "pending"
	CheckPassed  = "passed"
	CheckFailed  = "failed"
)

// Task statuses.
const (
	TaskTodo    = "todo"
	TaskDoing   = "doing"
	TaskDone    = "done"
	TaskSkipped = "skipped"
)

// Plan is a goal broken into ordered waves.
type Plan struct {
	ID int64 `json:"id"`
	// Code is three letters, made from the first title, that no other plan has.
	Code       string     `json:"code"`
	Title      string     `json:"title"`
	Goal       string     `json:"goal"`
	Context    string     `json:"context,omitempty"`
	Kind       string     `json:"kind"`
	Folder     string     `json:"folder,omitempty"` // where agents are started
	Status     string     `json:"status"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	Waves      []*Wave    `json:"waves"`
	Repository Repository `json:"repository,omitzero"`
	Links      []*Link    `json:"links,omitempty"` // those of stories are with the story
	// Revisions are in order, without their plans.
	Revisions []*Revision `json:"revisions,omitempty"`
}

// Wave is a set of stories that can be worked on in parallel.
type Wave struct {
	ID       int64    `json:"id"`
	Position int      `json:"position"`
	Title    string   `json:"title"`
	Goal     string   `json:"goal,omitempty"`
	Stories  []*Story `json:"stories"`
	// HumanChecks are for the person, once the stories are finished.
	HumanChecks []*HumanCheck `json:"human_checks,omitempty"`
}

// Story is the unit of work an agent claims.
type Story struct {
	ID int64 `json:"id"`
	// Code is the code of the plan and the number of the story in it: "MTP-3".
	Code          string    `json:"code"`
	Position      int       `json:"position"`
	Title         string    `json:"title"`
	Goal          string    `json:"goal"`
	Details       string    `json:"details"`
	Status        string    `json:"status"`
	Assignee      string    `json:"assignee,omitempty"`
	BlockedReason string    `json:"blocked_reason,omitempty"`
	Summary       string    `json:"summary,omitempty"`
	StartedAt     time.Time `json:"started_at,omitzero"`
	CompletedAt   time.Time `json:"completed_at,omitzero"`
	Acceptance    []*Check  `json:"acceptance_criteria"`
	PostSuccess   []*Check  `json:"post_success_checks"`
	Tasks         []*Task   `json:"tasks"`
	Links         []*Link   `json:"links,omitempty"`
	// Contributors are all agents that worked on it, in order. Assignee is only
	// the one that holds it, or held it last.
	Contributors []*Contributor `json:"worked_by,omitempty"`
	// AgentGone is set when the window that agenda opened for the assignee was
	// closed before the story was finished, and the agent has not called since.
	AgentGone bool `json:"agent_gone,omitempty"`
}

// Check is an acceptance criterion or a post-success check.
type Check struct {
	ID        int64     `json:"id"`
	Text      string    `json:"text"`
	Status    string    `json:"status"`
	Evidence  string    `json:"evidence,omitempty"`
	CheckedBy string    `json:"checked_by,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

// Task is one step inside a story.
type Task struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Details   string    `json:"details,omitempty"`
	Status    string    `json:"status"`
	Note      string    `json:"note,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// Closed reports whether no work is left on the story.
func (s *Story) Closed() bool { return s.Status == StoryDone || s.Status == StoryCancelled }

// Progress counts closed stories.
func (w *Wave) Progress() (closed, total int) {
	for _, s := range w.Stories {
		if s.Closed() {
			closed++
		}
	}
	return closed, len(w.Stories)
}

// Progress counts closed stories across all waves.
func (p *Plan) Progress() (closed, total int) {
	for _, w := range p.Waves {
		c, t := w.Progress()
		closed, total = closed+c, total+t
	}
	return closed, total
}

// CurrentWave is the first wave with work left, or nil when there is none.
// Waves after it are locked.
func (p *Plan) CurrentWave() *Wave {
	for _, w := range p.Waves {
		if closed, total := w.Progress(); closed < total || !w.validated() {
			return w
		}
	}
	return nil
}

// Wave states, which follow from the stories and the human checks.
const (
	WaveLocked = "locked"
	WaveOpen   = "open"
	// WaveValidating waits for the person, with every story finished.
	WaveValidating = "validating"
	WaveFinished   = "finished"
)

// State reports whether a wave of this plan is locked, open, waiting for the
// person or finished.
func (p *Plan) State(w *Wave) string {
	closed, total := w.Progress()
	switch {
	case closed == total && w.validated():
		return WaveFinished
	case w != p.CurrentWave():
		return WaveLocked
	case closed == total:
		return WaveValidating
	}
	return WaveOpen
}

// NeedsPerson reports whether the story cannot go on without the person.
func (s *Story) NeedsPerson() bool { return s.Status == StoryBlocked || s.AgentGone }

// NeedsPerson counts what waits for the person: a draft to review or activate,
// blocked stories, stories whose agent is gone, and human checks to carry out.
func (p *Plan) NeedsPerson() int {
	if p.Status == PlanDraft {
		return 1
	}
	n := 0
	for _, w := range p.Waves {
		n += p.NeedsPersonIn(w)
	}
	return n
}

// NeedsPersonIn counts what waits for the person in one wave of this plan.
func (p *Plan) NeedsPersonIn(w *Wave) int {
	if p.Status != PlanActive {
		return 0
	}
	n := 0
	for _, s := range w.Stories {
		if s.NeedsPerson() {
			n++
		}
	}
	if p.State(w) == WaveValidating {
		for _, c := range w.HumanChecks {
			if c.Status == CheckPending { // a failed one waits for the agents
				n++
			}
		}
	}
	return n
}

// NewPlan describes a plan to create. The agent that writes a plan is usually
// not the one that carries it out, and the work may be months away, so a plan
// has to hold everything the worker needs to know.
type NewPlan struct {
	Title      string      `json:"title" jsonschema:"short name of the plan"`
	Goal       string      `json:"goal" jsonschema:"the outcome that makes the whole plan worthwhile"`
	Context    string      `json:"context,omitempty" jsonschema:"background every story shares: constraints, conventions, decisions already made, where things live"`
	Kind       string      `json:"kind,omitempty" jsonschema:"the kind of software work, such as feature, bugfix, refactor, migration, infrastructure or operations; defaults to software"`
	Repository *Repository `json:"repository,omitempty" jsonschema:"where the code lives"`
	Waves      []NewWave   `json:"waves" jsonschema:"ordered; a wave opens only when every story in the one before it is done or cancelled"`
	Activate   bool        `json:"activate,omitempty" jsonschema:"true to make stories claimable at once; otherwise the plan stays a draft to be reviewed"`
}

// NewWave describes a wave to create.
type NewWave struct {
	Title       string          `json:"title" jsonschema:"short name of the wave"`
	Goal        string          `json:"goal,omitempty" jsonschema:"what is true once this wave is finished"`
	Stories     []NewStory      `json:"stories" jsonschema:"stories that can be worked on in parallel"`
	HumanChecks []NewHumanCheck `json:"human_checks,omitempty" jsonschema:"what the person should look at when the stories are finished; the next wave waits until they pass it, so only add what needs human eyes"`
}

// NewStory describes a story to create.
type NewStory struct {
	Title       string    `json:"title" jsonschema:"short name of the story"`
	Goal        string    `json:"goal" jsonschema:"one clear outcome"`
	Details     string    `json:"details" jsonschema:"everything a less capable model with no other context needs to do this well: approach, files or sources, interfaces, edge cases, what not to do; markdown is fine"`
	Acceptance  []string  `json:"acceptance_criteria" jsonschema:"at least one; statements that can be shown true or false"`
	PostSuccess []string  `json:"post_success_checks" jsonschema:"at least one; how to test the result in the real world after the criteria pass"`
	Tasks       []NewTask `json:"tasks,omitempty" jsonschema:"ordered steps of the work itself, not of testing the checks; more can be added while working"`
}

// NewTask describes a task to create.
type NewTask struct {
	Title   string `json:"title" jsonschema:"short name of the step"`
	Details string `json:"details,omitempty" jsonschema:"how to do it, when the title is not enough"`
}

func validateTasks(tasks []NewTask) error {
	for i := range tasks {
		if err := required(fmt.Sprintf("task %d title", i+1), &tasks[i].Title); err != nil {
			return err
		}
	}
	return nil
}

func (n *NewStory) validate() error {
	if err := required("title", &n.Title); err != nil {
		return err
	}
	if err := required("goal", &n.Goal); err != nil {
		return err
	}
	if err := required("details", &n.Details); err != nil {
		return err
	}
	if len(n.Acceptance) == 0 {
		return errors.New("acceptance_criteria needs at least one entry")
	}
	if len(n.PostSuccess) == 0 {
		return errors.New("post_success_checks needs at least one entry")
	}
	return errors.Join(
		requiredAll("acceptance_criteria entry", n.Acceptance),
		requiredAll("post_success_checks entry", n.PostSuccess),
		validateTasks(n.Tasks))
}

func validateStories(stories []NewStory) error {
	if len(stories) == 0 {
		return errors.New("at least one story is required")
	}
	for i := range stories {
		if err := stories[i].validate(); err != nil {
			return fmt.Errorf("story %d %q: %w", i+1, stories[i].Title, err)
		}
	}
	return nil
}

func validateWaves(waves []NewWave) error {
	if len(waves) == 0 {
		return errors.New("at least one wave is required")
	}
	for i := range waves {
		w := &waves[i]
		err := required("title", &w.Title)
		if err == nil {
			err = validateStories(w.Stories)
		}
		if err == nil {
			err = validateHumanChecks(w.HumanChecks)
		}
		if err != nil {
			return fmt.Errorf("wave %d %q: %w", i+1, w.Title, err)
		}
	}
	return nil
}

const defaultKind = "software"

func (n *NewPlan) validate() error {
	if err := required("title", &n.Title); err != nil {
		return err
	}
	if err := required("goal", &n.Goal); err != nil {
		return err
	}
	if required("kind", &n.Kind) != nil {
		n.Kind = defaultKind
	}
	if n.Repository != nil {
		if err := n.Repository.validate(); err != nil {
			return err
		}
	}
	return validateWaves(n.Waves)
}

// CreatePlan stores a whole plan, or nothing if any part of it is invalid.
func (s *Store) CreatePlan(ctx context.Context, actor string, n NewPlan) (*Plan, error) {
	if err := n.validate(); err != nil {
		return nil, err
	}
	status := PlanDraft
	if n.Activate {
		status = PlanActive
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		now := s.now().UnixMilli()
		id, err := insert(tx, `INSERT INTO plans (title, goal, context, kind, status, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n.Title, n.Goal, n.Context, n.Kind, status, actor, now, now)
		if err != nil {
			return 0, err
		}
		if err := nameNewPlans(tx); err != nil {
			return 0, err
		}
		if n.Repository != nil {
			if err := setRepository(tx, id, *n.Repository); err != nil {
				return 0, err
			}
		}
		if err := insertWaves(tx, id, n.Waves); err != nil {
			return 0, err
		}
		if err := s.log(tx, id, 0, actor, "plan_created", "Created the plan as "+status); err != nil {
			return 0, err
		}
		if status == PlanActive {
			return id, s.announceWave(tx, id, true)
		}
		return id, nil
	})
}

// AddWaves appends waves to a plan. A finished plan becomes active again.
func (s *Store) AddWaves(ctx context.Context, actor string, planID int64, waves []NewWave) (*Plan, error) {
	if err := validateWaves(waves); err != nil {
		return nil, err
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		if err := s.extendPlan(tx, planID, actor); err != nil {
			return 0, err
		}
		for _, w := range waves {
			if err := s.log(tx, planID, 0, actor, "wave_added", "Added wave "+w.Title); err != nil {
				return 0, err
			}
		}
		return planID, insertWaves(tx, planID, waves)
	})
}

// AddStories appends stories to a wave. A finished plan becomes active again.
func (s *Store) AddStories(ctx context.Context, actor string, waveID int64, stories []NewStory) (*Plan, error) {
	if err := validateStories(stories); err != nil {
		return nil, err
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		var planID int64
		if err := tx.QueryRow("SELECT plan_id FROM waves WHERE id = ?", waveID).Scan(&planID); err != nil {
			return 0, notFound(err, "wave", waveID)
		}
		if err := s.extendPlan(tx, planID, actor); err != nil {
			return 0, err
		}
		for _, st := range stories {
			id, err := insertStory(tx, waveID, st)
			if err != nil {
				return 0, err
			}
			if err := s.log(tx, planID, id, actor, "story_added", "Added the story"); err != nil {
				return 0, err
			}
		}
		return planID, nil
	})
}

// extendPlan checks that work can be added to a plan, reopening a finished one.
func (s *Store) extendPlan(tx *sql.Tx, planID int64, actor string) error {
	status, err := planStatus(tx, planID)
	if err != nil {
		return err
	}
	if err := refuseUnderReview(tx, planID); err != nil {
		return err
	}
	switch status {
	case PlanArchived:
		return fmt.Errorf("plan %d is archived; make it active before adding to it", planID)
	case PlanDone:
		return s.setPlanStatus(tx, planID, actor, PlanActive)
	}
	return s.touchPlan(tx, planID)
}

// SetPlanStatus activates, pauses or archives a plan. "done" is not accepted: a
// plan is done when its stories are.
func (s *Store) SetPlanStatus(ctx context.Context, actor string, planID int64, status string) (*Plan, error) {
	from := map[string][]string{
		PlanActive:   {PlanDraft, PlanPaused, PlanArchived},
		PlanPaused:   {PlanActive},
		PlanArchived: {PlanDraft, PlanActive, PlanPaused, PlanDone},
	}
	allowed, ok := from[status]
	if !ok {
		return nil, fmt.Errorf("a plan can be set to active, paused or archived, not %q; it becomes done when its stories are", status)
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		current, err := planStatus(tx, planID)
		if err != nil || current == status {
			return planID, err
		}
		if !slices.Contains(allowed, current) {
			return 0, fmt.Errorf("plan %d is %s and cannot become %s", planID, current, status)
		}
		if status == PlanActive {
			if err := refuseUnderReview(tx, planID); err != nil {
				return 0, err
			}
			// An archived plan may have been finished already.
			var open bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM stories s JOIN waves w ON w.id = s.wave_id
				WHERE w.plan_id = ?1 AND s.status NOT IN ('done', 'cancelled'))
				OR EXISTS (SELECT 1 FROM human_checks h JOIN waves w ON w.id = h.wave_id
				WHERE w.plan_id = ?1 AND h.status <> 'passed')`, planID).Scan(&open); err != nil {
				return 0, err
			}
			if !open {
				status = PlanDone
			}
		}
		if err := s.setPlanStatus(tx, planID, actor, status); err != nil || status != PlanActive {
			return planID, err
		}
		return planID, s.announceWave(tx, planID, true)
	})
}

// announceWave tells agents that a plan's current wave has stories to claim:
// everyone when the plan starts, and after that only those who worked on it. If
// the wave only waits for the person, it records that instead.
func (s *Store) announceWave(tx *sql.Tx, planID int64, everyone bool) error {
	p, err := loadPlan(tx, planID)
	if err != nil {
		return err
	}
	if w := p.CurrentWave(); p.State(w) == WaveValidating {
		return s.readyForPerson(tx, p, w)
	}
	agents, err := s.recentAgents(tx)
	if err != nil {
		return err
	}
	if !everyone {
		involved := map[string]bool{}
		if err := query(tx, func(r *sql.Rows) error {
			var name string
			err := r.Scan(&name)
			involved[name] = true
			return err
		}, "SELECT DISTINCT actor FROM activity WHERE plan_id = ? AND story_id IS NOT NULL", planID); err != nil {
			return err
		}
		agents = slices.DeleteFunc(agents, func(name string) bool { return !involved[name] })
	}
	w := p.CurrentWave()
	closed, total := w.Progress()
	return s.notify(tx, planID, 0, fmt.Sprintf("Wave %d %q is open", w.Position, w.Title),
		fmt.Sprintf("Plan %d %q has %d stories left in this wave. Claim the next one if you are free.", p.ID, p.Title, total-closed), agents...)
}

func (s *Store) setPlanStatus(tx *sql.Tx, planID int64, actor, status string) error {
	if _, err := tx.Exec("UPDATE plans SET status = ?, updated_at = ? WHERE id = ?", status, s.now().UnixMilli(), planID); err != nil {
		return err
	}
	return s.log(tx, planID, 0, actor, "plan_"+status, "Plan is now "+status)
}

func (s *Store) touchPlan(tx *sql.Tx, planID int64) error {
	_, err := tx.Exec("UPDATE plans SET updated_at = ? WHERE id = ?", s.now().UnixMilli(), planID)
	return err
}

func planStatus(tx *sql.Tx, planID int64) (string, error) {
	var status string
	err := tx.QueryRow("SELECT status FROM plans WHERE id = ?", planID).Scan(&status)
	return status, notFound(err, "plan", planID)
}

// changePlan runs fn in a write transaction and returns the plan it changed.
func (s *Store) changePlan(ctx context.Context, fn func(*sql.Tx) (int64, error)) (*Plan, error) {
	var plan *Plan
	err := s.write(ctx, func(tx *sql.Tx) error {
		id, err := fn(tx)
		if err != nil {
			return err
		}
		plan, err = loadPlan(tx, id)
		return err
	})
	return plan, err
}

func insertWaves(tx *sql.Tx, planID int64, waves []NewWave) error {
	for _, w := range waves {
		id, err := insert(tx, `INSERT INTO waves (plan_id, position, title, goal)
			VALUES (?1, (SELECT COALESCE(MAX(position), 0) + 1 FROM waves WHERE plan_id = ?1), ?2, ?3)`,
			planID, w.Title, w.Goal)
		if err != nil {
			return err
		}
		for _, st := range w.Stories {
			if _, err := insertStory(tx, id, st); err != nil {
				return err
			}
		}
		if err := insertHumanChecks(tx, id, w.HumanChecks); err != nil {
			return err
		}
	}
	return nil
}

func insertStory(tx *sql.Tx, waveID int64, n NewStory) (int64, error) {
	id, err := insert(tx, `INSERT INTO stories (wave_id, position, title, goal, details)
		VALUES (?1, (SELECT COALESCE(MAX(position), 0) + 1 FROM stories WHERE wave_id = ?1), ?2, ?3, ?4)`,
		waveID, n.Title, n.Goal, n.Details)
	if err != nil {
		return 0, err
	}
	return id, errors.Join(
		insertChecks(tx, id, Acceptance, n.Acceptance),
		insertChecks(tx, id, PostSuccess, n.PostSuccess),
		insertTasks(tx, id, n.Tasks))
}

func insertChecks(tx *sql.Tx, storyID int64, kind string, texts []string) error {
	for _, text := range texts {
		if _, err := tx.Exec(`INSERT INTO checks (story_id, kind, position, text)
			VALUES (?1, ?2, (SELECT COALESCE(MAX(position), 0) + 1 FROM checks WHERE story_id = ?1 AND kind = ?2), ?3)`,
			storyID, kind, text); err != nil {
			return err
		}
	}
	return nil
}

func insertTasks(tx *sql.Tx, storyID int64, tasks []NewTask) error {
	for _, t := range tasks {
		if _, err := tx.Exec(`INSERT INTO tasks (story_id, position, title, details)
			VALUES (?1, (SELECT COALESCE(MAX(position), 0) + 1 FROM tasks WHERE story_id = ?1), ?2, ?3)`,
			storyID, t.Title, t.Details); err != nil {
			return err
		}
	}
	return nil
}

// Plan returns one plan as a full tree.
func (s *Store) Plan(ctx context.Context, id int64) (plan *Plan, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		plan, err = loadPlan(tx, id)
		return err
	})
	return plan, err
}

// Plans returns plans as full trees, the most recently created first. With no
// statuses it returns everything except archived plans.
func (s *Store) Plans(ctx context.Context, statuses ...string) (plans []*Plan, err error) {
	if len(statuses) == 0 {
		statuses = []string{PlanDraft, PlanActive, PlanPaused, PlanDone}
	}
	err = s.read(ctx, func(tx *sql.Tx) error {
		plans, err = loadPlans(tx, "status IN (SELECT value FROM json_each(?))", jsonList(statuses))
		return err
	})
	return plans, err
}

func loadPlan(tx *sql.Tx, id int64) (*Plan, error) {
	plans, err := loadPlans(tx, "id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(plans) == 0 {
		return nil, notFound(sql.ErrNoRows, "plan", id)
	}
	return plans[0], nil
}

// numberStories sets the codes of the stories. They count in the order in which
// stories were added, so that new ones do not change the codes of the others.
func (p *Plan) numberStories() {
	var stories []*Story
	for _, w := range p.Waves {
		stories = append(stories, w.Stories...)
	}
	slices.SortFunc(stories, func(a, b *Story) int { return cmp.Compare(a.ID, b.ID) })
	for i, st := range stories {
		st.Code = fmt.Sprintf("%s-%d", p.Code, i+1)
	}
}

// loadPlans builds the trees of every plan matching where, a condition on the
// plans table with a single parameter.
func loadPlans(tx *sql.Tx, where string, arg any) ([]*Plan, error) {
	plans := []*Plan{}
	planByID := map[int64]*Plan{}
	err := query(tx, func(r *sql.Rows) error {
		p := &Plan{Waves: []*Wave{}}
		if err := r.Scan(&p.ID, &p.Code, &p.Title, &p.Goal, &p.Context, &p.Kind, &p.Folder, &p.Status, &p.CreatedBy, millis{&p.CreatedAt}, millis{&p.UpdatedAt}, &p.Repository.URL, &p.Repository.Branch); err != nil {
			return err
		}
		plans, planByID[p.ID] = append(plans, p), p
		return nil
	}, `SELECT id, code, title, goal, context, kind, folder, status, created_by, created_at, updated_at, repository, branch
		FROM plans WHERE `+where+` ORDER BY id DESC`, arg)
	if err != nil {
		return nil, err
	}

	inPlans := "(SELECT id FROM plans WHERE " + where + ")"
	waveByID := map[int64]*Wave{}
	err = query(tx, func(r *sql.Rows) error {
		var planID int64
		w := &Wave{Stories: []*Story{}}
		if err := r.Scan(&w.ID, &planID, &w.Position, &w.Title, &w.Goal); err != nil {
			return err
		}
		waveByID[w.ID] = w
		planByID[planID].Waves = append(planByID[planID].Waves, w)
		return nil
	}, `SELECT id, plan_id, position, title, goal FROM waves
		WHERE plan_id IN `+inPlans+` ORDER BY plan_id, position`, arg)
	if err != nil {
		return nil, err
	}

	err = query(tx, func(r *sql.Rows) error {
		var planID int64
		v := &Revision{}
		if err := r.Scan(&v.ID, &planID, &v.Number, &v.Author, &v.Summary, &v.Final, &v.Changes, millis{&v.CreatedAt}, &v.Program, &v.Model); err != nil {
			return err
		}
		planByID[planID].Revisions = append(planByID[planID].Revisions, v)
		return nil
	}, `SELECT id, plan_id, number, author, summary, final, plan <> '', created_at, program, model FROM revisions
		WHERE plan_id IN `+inPlans+` ORDER BY plan_id, number`, arg)
	if err != nil {
		return nil, err
	}

	inWaves := "(SELECT id FROM waves WHERE plan_id IN " + inPlans + ")"
	err = query(tx, func(r *sql.Rows) error {
		var waveID int64
		var text string
		c := &HumanCheck{}
		if err := r.Scan(&c.ID, &waveID, &text, &c.Status, &c.Note, millis{&c.CheckedAt}); err != nil {
			return err
		}
		waveByID[waveID].HumanChecks = append(waveByID[waveID].HumanChecks, c)
		return json.Unmarshal([]byte(text), &c.NewHumanCheck)
	}, `SELECT id, wave_id, instructions, status, note, checked_at FROM human_checks
		WHERE wave_id IN `+inWaves+` ORDER BY wave_id, position`, arg)
	if err != nil {
		return nil, err
	}

	storyByID := map[int64]*Story{}
	err = query(tx, func(r *sql.Rows) error {
		var waveID int64
		s := &Story{Acceptance: []*Check{}, PostSuccess: []*Check{}, Tasks: []*Task{}}
		if err := r.Scan(&s.ID, &waveID, &s.Position, &s.Title, &s.Goal, &s.Details, &s.Status, &s.Assignee,
			&s.BlockedReason, &s.Summary, millis{&s.StartedAt}, millis{&s.CompletedAt}, &s.AgentGone); err != nil {
			return err
		}
		storyByID[s.ID] = s
		waveByID[waveID].Stories = append(waveByID[waveID].Stories, s)
		return nil
	}, `SELECT id, wave_id, position, title, goal, details, status, assignee, blocked_reason, summary, started_at, completed_at,
			status IN ('in_progress', 'verifying') AND COALESCE(
				(SELECT closed_at FROM windows WHERE story_id = stories.id AND agent = assignee ORDER BY windows.id DESC LIMIT 1)
				>= COALESCE((SELECT last_seen FROM agents WHERE name = assignee), 0), FALSE)
		FROM stories WHERE wave_id IN `+inWaves+` ORDER BY wave_id, position`, arg)
	if err != nil {
		return nil, err
	}

	for _, p := range plans {
		p.numberStories()
	}

	inStories := "(SELECT id FROM stories WHERE wave_id IN " + inWaves + ")"
	err = query(tx, func(r *sql.Rows) error {
		var storyID int64
		var kind string
		c := &Check{}
		if err := r.Scan(&c.ID, &storyID, &kind, &c.Text, &c.Status, &c.Evidence, &c.CheckedBy, millis{&c.CheckedAt}); err != nil {
			return err
		}
		if s := storyByID[storyID]; kind == Acceptance {
			s.Acceptance = append(s.Acceptance, c)
		} else {
			s.PostSuccess = append(s.PostSuccess, c)
		}
		return nil
	}, `SELECT id, story_id, kind, text, status, evidence, checked_by, checked_at FROM checks
		WHERE story_id IN `+inStories+` ORDER BY story_id, kind, position`, arg)
	if err != nil {
		return nil, err
	}

	err = query(tx, func(r *sql.Rows) error {
		var storyID int64
		t := &Task{}
		if err := r.Scan(&t.ID, &storyID, &t.Title, &t.Details, &t.Status, &t.Note, &t.UpdatedBy, millis{&t.UpdatedAt}); err != nil {
			return err
		}
		storyByID[storyID].Tasks = append(storyByID[storyID].Tasks, t)
		return nil
	}, `SELECT id, story_id, title, details, status, note, updated_by, updated_at FROM tasks
		WHERE story_id IN `+inStories+` ORDER BY story_id, position`, arg)
	if err != nil {
		return nil, err
	}

	err = query(tx, func(r *sql.Rows) error {
		var storyID int64
		c := &Contributor{}
		if err := r.Scan(&storyID, &c.Agent, &c.Program, &c.Model, &c.Completed, millis{&c.From}, millis{&c.To}); err != nil {
			return err
		}
		storyByID[storyID].Contributors = append(storyByID[storyID].Contributors, c)
		return nil
	}, `SELECT story_id, actor, program, model, MAX(kind = 'story_verifying'), MIN(at), MAX(at) FROM activity
		WHERE story_id IN `+inStories+` AND `+worked+`
		GROUP BY story_id, actor, program, model ORDER BY story_id, MIN(id)`, arg)
	if err != nil {
		return nil, err
	}

	err = query(tx, func(r *sql.Rows) error {
		var planID int64
		l := &Link{}
		if err := r.Scan(&l.ID, &planID, &l.StoryID, &l.Kind, &l.Title, &l.URL, &l.AddedBy, millis{&l.AddedAt}); err != nil {
			return err
		}
		if st := storyByID[l.StoryID]; st != nil {
			st.Links = append(st.Links, l)
		} else {
			planByID[planID].Links = append(planByID[planID].Links, l)
		}
		return nil
	}, `SELECT id, plan_id, COALESCE(story_id, 0), kind, title, url, added_by, added_at FROM links
		WHERE plan_id IN `+inPlans+` ORDER BY id`, arg)
	return plans, err
}
