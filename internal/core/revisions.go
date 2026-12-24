package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Revision is one version of a draft under review. Several agents can propose
// revisions side by side. One of them, or a merger of them, becomes the final
// one. Revision 1 is the plan as it was before the review.
type Revision struct {
	ID      int64  `json:"-"`
	Number  int    `json:"number"`
	Author  string `json:"author"`
	Program string `json:"program,omitempty"`
	Model   string `json:"model,omitempty"`
	Summary string `json:"summary"`
	Final   bool   `json:"final,omitempty"`
	// Changes says whether there is a plan with the critique.
	Changes   bool      `json:"has_plan"`
	CreatedAt time.Time `json:"created_at"`
	// Plan is only filled in by Store.Revision.
	Plan *NewPlan `json:"plan,omitempty"`
}

// NewRevision is a critique of a draft, usually with an improved plan.
type NewRevision struct {
	Summary    string   `json:"summary" jsonschema:"your critique: what is wrong or missing in which revision, and what you changed and why"`
	Plan       *NewPlan `json:"plan,omitempty" jsonschema:"the whole improved plan, not only what changed; leave out to only give a critique"`
	FromPlanID int64    `json:"from_plan_id,omitempty" jsonschema:"instead of plan: another draft that is really a version of this plan; it is copied here and archived"`
}

// FinalRevision settles a review with an existing revision or a new plan.
type FinalRevision struct {
	Latest  int      `json:"latest_revision" jsonschema:"the highest revision number you have read; refused if there are newer ones"`
	Adopt   int      `json:"adopt_revision,omitempty" jsonschema:"make this revision final as it is"`
	Plan    *NewPlan `json:"plan,omitempty" jsonschema:"instead of adopt_revision: the whole merged plan"`
	Summary string   `json:"summary,omitempty" jsonschema:"what was adopted from which revision, and what was rejected and why; required with plan"`
}

// By names the author and what was behind the name.
func (r *Revision) By() string { return attribution(r.Author, r.Program, r.Model) }

// Final returns the revision that settled the review, or nil.
func (p *Plan) Final() *Revision {
	for _, r := range p.Revisions {
		if r.Final {
			return r
		}
	}
	return nil
}

// UnderReview reports whether there are revisions and none is final yet. Such
// a plan has never been active.
func (p *Plan) UnderReview() bool { return len(p.Revisions) > 0 && p.Final() == nil }

// latest is the number of the newest revision. A plan that was never revised
// counts as its own first one.
func (p *Plan) latest() int { return max(1, len(p.Revisions)) }

// asNew describes the plan the way it would be created. Cancelled stories are
// left out.
func (p *Plan) asNew() *NewPlan {
	n := &NewPlan{Title: p.Title, Goal: p.Goal, Context: p.Context, Kind: p.Kind}
	if p.Repository.URL != "" {
		n.Repository = &p.Repository
	}
	for _, w := range p.Waves {
		nw := NewWave{Title: w.Title, Goal: w.Goal}
		for _, c := range w.HumanChecks {
			nw.HumanChecks = append(nw.HumanChecks, c.NewHumanCheck)
		}
		for _, st := range w.Stories {
			if st.Status == StoryCancelled {
				continue
			}
			ns := NewStory{Title: st.Title, Goal: st.Goal, Details: st.Details}
			for _, c := range st.Acceptance {
				ns.Acceptance = append(ns.Acceptance, c.Text)
			}
			for _, c := range st.PostSuccess {
				ns.PostSuccess = append(ns.PostSuccess, c.Text)
			}
			for _, t := range st.Tasks {
				ns.Tasks = append(ns.Tasks, NewTask{Title: t.Title, Details: t.Details})
			}
			nw.Stories = append(nw.Stories, ns)
		}
		if len(nw.Stories) > 0 {
			n.Waves = append(n.Waves, nw)
		}
	}
	return n
}

func (n *NewPlan) validateRevision() error {
	if n.Activate {
		return errors.New("a revision cannot activate the plan; leave activate out")
	}
	return n.validate()
}

// ProposeRevision adds a revision to a draft. From the first one on, the draft
// itself stays as it is until the review is settled.
func (s *Store) ProposeRevision(ctx context.Context, actor string, planID int64, n NewRevision) (*Plan, error) {
	if err := required("summary", &n.Summary); err != nil {
		return nil, err
	}
	if n.Plan != nil {
		if n.FromPlanID != 0 {
			return nil, errors.New("give plan or from_plan_id, not both")
		}
		if err := n.Plan.validateRevision(); err != nil {
			return nil, err
		}
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		p, err := loadPlan(tx, planID)
		if err != nil {
			return 0, err
		}
		if err := p.refuseRevisions(); err != nil {
			return 0, err
		}
		author, content := actor, n.Plan
		if n.FromPlanID != 0 {
			if author, content, err = s.absorb(tx, actor, p, n.FromPlanID); err != nil {
				return 0, err
			}
		}
		if err := s.keepOriginal(tx, p); err != nil {
			return 0, err
		}
		r, err := s.addRevision(tx, p, author, n.Summary, content, false)
		if err != nil {
			return 0, err
		}
		return planID, errors.Join(
			s.touchPlan(tx, planID),
			s.log(tx, planID, 0, actor, "revision_proposed", fmt.Sprintf("Proposed revision %d", r.Number)),
			s.notifyUser(tx, actor, planID, fmt.Sprintf("Plan %d has a new revision %d", planID, r.Number),
				fmt.Sprintf("%s on %q:\n%s", author, p.Title, n.Summary)))
	})
}

// refuseRevisions says why no revision can be proposed, if that is so.
func (p *Plan) refuseRevisions() error {
	if r := p.Final(); r != nil {
		return fmt.Errorf("plan %d is final since revision %d; change it with edit_story, add_stories, add_waves or cancel_story", p.ID, r.Number)
	}
	if p.Status != PlanDraft {
		return fmt.Errorf("plan %d is %s; only a draft can be revised", p.ID, p.Status)
	}
	return nil
}

// absorb takes the content of another draft for a revision of p, and archives
// that draft.
func (s *Store) absorb(tx *sql.Tx, actor string, p *Plan, otherID int64) (author string, content *NewPlan, err error) {
	if otherID == p.ID {
		return "", nil, errors.New("a plan cannot be a revision of itself")
	}
	other, err := loadPlan(tx, otherID)
	if err != nil {
		return "", nil, err
	}
	if other.Status != PlanDraft || len(other.Revisions) > 0 {
		return "", nil, fmt.Errorf("plan %d cannot become a revision: it has to be a draft without revisions of its own", otherID)
	}
	content = other.asNew()
	if err := content.validate(); err != nil {
		return "", nil, fmt.Errorf("plan %d: %w", otherID, err)
	}
	return other.CreatedBy, content, errors.Join(
		s.setPlanStatus(tx, otherID, actor, PlanArchived),
		s.log(tx, otherID, 0, actor, "plan_absorbed", fmt.Sprintf("Became a revision of plan %d", p.ID)))
}

// FinalizePlan settles a review. The final revision replaces the draft, and
// from then on the plan takes no more revisions, only edits.
func (s *Store) FinalizePlan(ctx context.Context, actor string, planID int64, f FinalRevision) (*Plan, error) {
	if (f.Adopt != 0) == (f.Plan != nil) {
		return nil, errors.New("give either adopt_revision or plan")
	}
	if f.Plan != nil {
		if err := errors.Join(required("summary", &f.Summary), f.Plan.validateRevision()); err != nil {
			return nil, err
		}
	} else if required("summary", &f.Summary) != nil {
		f.Summary = fmt.Sprintf("Adopted revision %d as it is", f.Adopt)
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		p, err := loadPlan(tx, planID)
		if err != nil {
			return 0, err
		}
		if !p.UnderReview() { // one that is may also have been archived
			if err := p.refuseRevisions(); err != nil {
				return 0, err
			}
		}
		if latest := p.latest(); f.Latest != latest {
			return 0, fmt.Errorf("the latest revision of plan %d is %d, not %d; read the ones you have not seen with get_revision first", planID, latest, f.Latest)
		}
		if err := s.keepOriginal(tx, p); err != nil {
			return 0, err
		}
		content := f.Plan
		if content == nil {
			r, err := loadRevision(tx, p, f.Adopt)
			if err != nil {
				return 0, err
			}
			if content = r.Plan; content == nil {
				return 0, fmt.Errorf("revision %d is only a critique; there is no plan in it to adopt", f.Adopt)
			}
		}
		if f.Adopt != 1 { // the draft still is revision 1
			if err := replaceContent(tx, planID, content); err != nil {
				return 0, err
			}
		}
		people := []string{p.CreatedBy}
		for _, r := range p.Revisions {
			people = append(people, r.Author)
		}
		r, err := s.addRevision(tx, p, actor, f.Summary, content, true)
		if err != nil {
			return 0, err
		}
		subject := fmt.Sprintf("Plan %d is final", planID)
		body := fmt.Sprintf("%s settled %q with revision %d:\n%s", actor, content.Title, r.Number, f.Summary)
		return planID, errors.Join(
			s.touchPlan(tx, planID),
			s.log(tx, planID, 0, actor, "plan_finalized", fmt.Sprintf("Made revision %d final", r.Number)),
			s.notifyUser(tx, actor, planID, subject, body+"\n\nNothing can be claimed until the plan is activated."),
			s.notifyOthers(tx, actor, planID, subject, body, people))
	})
}

// notifyUser tells the person, unless they did it themselves.
func (s *Store) notifyUser(tx *sql.Tx, actor string, planID int64, subject, body string) error {
	if actor == User {
		return nil
	}
	return s.notify(tx, planID, 0, subject, body, User)
}

// notifyOthers tells the agents among names, except the actor.
func (s *Store) notifyOthers(tx *sql.Tx, actor string, planID int64, subject, body string, names []string) error {
	var to []string
	for _, name := range names {
		if name != actor && name != User {
			to = append(to, name)
		}
	}
	return s.notify(tx, planID, 0, subject, body, to...)
}

// keepOriginal stores the draft as revision 1, unless that has been done.
func (s *Store) keepOriginal(tx *sql.Tx, p *Plan) error {
	if len(p.Revisions) > 0 {
		return nil
	}
	_, err := s.addRevision(tx, p, p.CreatedBy, originalSummary, p.asNew(), false)
	return err
}

const originalSummary = "The original plan"

// addRevision stores the next revision and adds it to p. Content is nil for a
// critique without changes.
func (s *Store) addRevision(tx *sql.Tx, p *Plan, author, summary string, content *NewPlan, final bool) (*Revision, error) {
	text := ""
	if content != nil {
		b, err := json.Marshal(content)
		if err != nil {
			return nil, err
		}
		text = string(b)
	}
	r := &Revision{Number: len(p.Revisions) + 1, Author: author, Summary: summary, Final: final, Changes: content != nil, CreatedAt: s.now()}
	var err error
	if err = tx.QueryRow(`INSERT INTO revisions (plan_id, number, author, summary, plan, final, created_at, program, model)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7,
			COALESCE((SELECT program FROM agent_profiles WHERE name = ?3), ''),
			COALESCE((SELECT model FROM agent_profiles WHERE name = ?3), ''))
		RETURNING id, program, model`, p.ID, r.Number, author, summary, text, final, r.CreatedAt.UnixMilli()).
		Scan(&r.ID, &r.Program, &r.Model); err != nil {
		return nil, err
	}
	p.Revisions = append(p.Revisions, r)
	return r, nil
}

// replaceContent puts n in place of everything a draft says. Nobody can have
// worked on it. The history of the old stories stays, as part of the plan's.
func replaceContent(tx *sql.Tx, planID int64, n *NewPlan) error {
	if _, err := tx.Exec("UPDATE plans SET title = ?, goal = ?, context = ?, kind = ? WHERE id = ?",
		n.Title, n.Goal, n.Context, cmp.Or(n.Kind, defaultKind), planID); err != nil {
		return err
	}
	if n.Repository != nil { // otherwise it stays as it is
		if err := setRepository(tx, planID, *n.Repository); err != nil {
			return err
		}
	}
	const stories = "(SELECT s.id FROM stories s JOIN waves w ON w.id = s.wave_id WHERE w.plan_id = ?)"
	for _, q := range []string{
		"UPDATE activity SET story_id = NULL WHERE story_id IN " + stories,
		"UPDATE messages SET story_id = NULL WHERE story_id IN " + stories,
		// The same address may already be linked to the plan itself.
		"UPDATE OR IGNORE links SET story_id = NULL WHERE story_id IN " + stories,
		"DELETE FROM links WHERE story_id IN " + stories,
		"DELETE FROM checks WHERE story_id IN " + stories,
		"DELETE FROM tasks WHERE story_id IN " + stories,
		"DELETE FROM stories WHERE wave_id IN (SELECT id FROM waves WHERE plan_id = ?)",
		"DELETE FROM human_checks WHERE wave_id IN (SELECT id FROM waves WHERE plan_id = ?)",
		"DELETE FROM waves WHERE plan_id = ?",
	} {
		if _, err := tx.Exec(q, planID); err != nil {
			return err
		}
	}
	return insertWaves(tx, planID, n.Waves)
}

// refuseUnderReview keeps a draft as it is while there are open revisions.
func refuseUnderReview(tx *sql.Tx, planID int64) error {
	var open bool
	err := tx.QueryRow("SELECT COUNT(*) > 0 AND COALESCE(MAX(final), 0) = 0 FROM revisions WHERE plan_id = ?", planID).Scan(&open)
	if err == nil && open {
		err = fmt.Errorf("plan %d is under review; use propose_revision to suggest changes, or make one revision final first: with finalize_plan, or with a on a revision in the terminal UI", planID)
	}
	return err
}

// Revision returns one revision with its plan. Revision 1 of a plan that was
// never revised is the plan as it is now.
func (s *Store) Revision(ctx context.Context, planID int64, number int) (r *Revision, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		p, err := loadPlan(tx, planID)
		if err != nil {
			return err
		}
		r, err = loadRevision(tx, p, number)
		return err
	})
	return r, err
}

func loadRevision(tx *sql.Tx, p *Plan, number int) (*Revision, error) {
	if number < 1 || number > p.latest() {
		return nil, fmt.Errorf("plan %d has no revision %d; the latest is %d", p.ID, number, p.latest())
	}
	if len(p.Revisions) == 0 {
		return &Revision{Number: 1, Author: p.CreatedBy, Summary: originalSummary, Changes: true, CreatedAt: p.CreatedAt, Plan: p.asNew()}, nil
	}
	r := *p.Revisions[number-1]
	if !r.Changes {
		return &r, nil
	}
	var text string
	if err := tx.QueryRow("SELECT plan FROM revisions WHERE id = ?", r.ID).Scan(&text); err != nil {
		return nil, err
	}
	r.Plan = &NewPlan{}
	return &r, json.Unmarshal([]byte(text), r.Plan)
}
