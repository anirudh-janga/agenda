package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// NewHumanCheck tells the person how to look at what a wave produced.
type NewHumanCheck struct {
	Title    string   `json:"title" jsonschema:"what the person will look at"`
	Setup    []string `json:"setup,omitempty" jsonschema:"steps to get it running, with exact commands, folders and URLs"`
	Steps    []string `json:"steps" jsonschema:"at least one; what to do and look at, in order"`
	Confirm  []string `json:"confirm" jsonschema:"at least one; what the person should see if it is right"`
	Teardown []string `json:"teardown,omitempty" jsonschema:"steps to stop and clean up everything that setup started"`
}

// HumanCheck is a check that only the person can pass or fail.
type HumanCheck struct {
	ID int64 `json:"id"`
	NewHumanCheck
	Status    string    `json:"status"`
	Note      string    `json:"note,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

func (n *NewHumanCheck) validate() error {
	if err := required("title", &n.Title); err != nil {
		return err
	}
	if len(n.Steps) == 0 {
		return errors.New("steps needs at least one entry")
	}
	if len(n.Confirm) == 0 {
		return errors.New("confirm needs at least one entry")
	}
	return errors.Join(
		requiredAll("setup entry", n.Setup),
		requiredAll("steps entry", n.Steps),
		requiredAll("confirm entry", n.Confirm),
		requiredAll("teardown entry", n.Teardown))
}

func validateHumanChecks(checks []NewHumanCheck) error {
	for i := range checks {
		if err := checks[i].validate(); err != nil {
			return fmt.Errorf("human check %d %q: %w", i+1, checks[i].Title, err)
		}
	}
	return nil
}

// validated reports whether the person has passed every human check.
func (w *Wave) validated() bool {
	for _, c := range w.HumanChecks {
		if c.Status != CheckPassed {
			return false
		}
	}
	return true
}

// AddHumanChecks adds checks to a wave. If the wave was finished, it waits for
// the person again.
func (s *Store) AddHumanChecks(ctx context.Context, actor string, waveID int64, checks []NewHumanCheck) (*Plan, error) {
	if len(checks) == 0 {
		return nil, errors.New("give at least one check")
	}
	if err := validateHumanChecks(checks); err != nil {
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
		if err := insertHumanChecks(tx, waveID, checks); err != nil {
			return 0, err
		}
		for _, c := range checks {
			if err := s.log(tx, planID, 0, actor, "human_check_added", "Added human check "+c.Title); err != nil {
				return 0, err
			}
		}
		p, err := loadPlan(tx, planID)
		if err != nil {
			return 0, err
		}
		for _, w := range p.Waves {
			if w.ID == waveID && p.Status == PlanActive && p.State(w) == WaveValidating {
				return planID, s.askPerson(tx, p, w)
			}
		}
		return planID, nil
	})
}

// HumanCheckEdit changes the instructions of a check. Fields that are nil are
// left alone.
type HumanCheckEdit struct {
	Title    *string  `json:"title,omitempty"`
	Setup    []string `json:"setup,omitempty" jsonschema:"replaces all setup steps"`
	Steps    []string `json:"steps,omitempty" jsonschema:"replaces all steps"`
	Confirm  []string `json:"confirm,omitempty" jsonschema:"replaces everything to confirm"`
	Teardown []string `json:"teardown,omitempty" jsonschema:"replaces all teardown steps"`
}

// EditHumanCheck improves the instructions of a check that has not passed.
func (s *Store) EditHumanCheck(ctx context.Context, actor string, id int64, e HumanCheckEdit) (*Plan, error) {
	if e.Title == nil && e.Setup == nil && e.Steps == nil && e.Confirm == nil && e.Teardown == nil {
		return nil, errors.New("nothing to change")
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		p, _, c, err := loadHumanCheck(tx, id)
		if err != nil {
			return 0, err
		}
		if err := refuseUnderReview(tx, p.ID); err != nil {
			return 0, err
		}
		if c.Status == CheckPassed {
			return 0, fmt.Errorf("human check %d has passed already; add another one instead", id)
		}
		n := c.NewHumanCheck
		if e.Title != nil {
			n.Title = *e.Title
		}
		for _, f := range []struct {
			to   *[]string
			from []string
		}{{&n.Setup, e.Setup}, {&n.Steps, e.Steps}, {&n.Confirm, e.Confirm}, {&n.Teardown, e.Teardown}} {
			if f.from != nil {
				*f.to = f.from
			}
		}
		if err := n.validate(); err != nil {
			return 0, err
		}
		text, err := json.Marshal(n)
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec("UPDATE human_checks SET instructions = ? WHERE id = ?", string(text), id); err != nil {
			return 0, err
		}
		return p.ID, errors.Join(s.touchPlan(tx, p.ID),
			s.log(tx, p.ID, 0, actor, "human_check_edited", "Changed human check "+n.Title))
	})
}

// RecordHumanCheck stores what the person saw. It takes no actor, because
// nobody else may do this: agents have no way to call it.
func (s *Store) RecordHumanCheck(ctx context.Context, id int64, passed bool, note string) (*Plan, error) {
	note = strings.TrimSpace(note)
	if !passed && note == "" {
		return nil, errors.New("say what was wrong, so that it can be fixed")
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		p, w, c, err := loadHumanCheck(tx, id)
		if err != nil {
			return 0, err
		}
		if p.Status != PlanActive && p.Status != PlanPaused {
			return 0, fmt.Errorf("plan %d is %s", p.ID, p.Status)
		}
		switch p.State(w) {
		case WaveValidating:
		case WaveFinished:
			return 0, fmt.Errorf("wave %d is finished already", w.Position)
		default:
			return 0, fmt.Errorf("wave %d cannot be checked yet; its stories, and the waves before it, have to be finished first", w.Position)
		}
		status, text := CheckPassed, c.Title
		if !passed {
			status = CheckFailed
		}
		if note != "" {
			text += ": " + note
		}
		if _, err := tx.Exec("UPDATE human_checks SET status = ?, note = ?, checked_at = ? WHERE id = ?",
			status, note, s.now().UnixMilli(), id); err != nil {
			return 0, err
		}
		if err := errors.Join(s.touchPlan(tx, p.ID), s.log(tx, p.ID, 0, User, "human_check_"+status, text)); err != nil {
			return 0, err
		}
		if !passed {
			to := []string{p.CreatedBy}
			for _, st := range w.Stories {
				to = append(to, st.Assignee)
			}
			return p.ID, s.tell(tx, User, p.ID, 0, fmt.Sprintf("Wave %d failed a human check", w.Position),
				fmt.Sprintf("%q did not pass:\n%s\n\nAdd a story to wave %d (ID %d) that fixes it, unless somebody already has. I will be asked to check again when it is done.",
					c.Title, note, w.Position, w.ID), to...)
		}
		if p, err = loadPlan(tx, p.ID); err != nil {
			return 0, err
		}
		if next := p.CurrentWave(); next != nil && next.ID == w.ID {
			return p.ID, nil // other checks are left
		}
		return p.ID, s.advance(tx, p, w)
	})
}

// askPerson tells the person that a wave is ready to look at. Checks that
// failed before are open again, since work was done after that.
func (s *Store) askPerson(tx *sql.Tx, p *Plan, w *Wave) error {
	if _, err := tx.Exec("UPDATE human_checks SET status = 'pending' WHERE wave_id = ? AND status = 'failed'", w.ID); err != nil {
		return err
	}
	var titles []string
	for _, c := range w.HumanChecks {
		if c.Status != CheckPassed {
			titles = append(titles, "- "+c.Title)
		}
	}
	return errors.Join(
		s.log(tx, p.ID, 0, System, "wave_validating", fmt.Sprintf("Wave %d %q is ready for the person to check", w.Position, w.Title)),
		s.notify(tx, p.ID, 0, fmt.Sprintf("Wave %d %q is ready for you to check", w.Position, w.Title),
			fmt.Sprintf("Every story in this wave of plan %d %q is finished. Open the wave under Plans, select a check to see its steps, and press v to record the result:\n%s",
				p.ID, p.Title, strings.Join(titles, "\n")), User))
}

func insertHumanChecks(tx *sql.Tx, waveID int64, checks []NewHumanCheck) error {
	for _, c := range checks {
		text, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO human_checks (wave_id, position, instructions)
			VALUES (?1, (SELECT COALESCE(MAX(position), 0) + 1 FROM human_checks WHERE wave_id = ?1), ?2)`,
			waveID, string(text)); err != nil {
			return err
		}
	}
	return nil
}

func loadHumanCheck(tx *sql.Tx, id int64) (*Plan, *Wave, *HumanCheck, error) {
	var planID int64
	if err := tx.QueryRow("SELECT w.plan_id FROM human_checks h JOIN waves w ON w.id = h.wave_id WHERE h.id = ?", id).Scan(&planID); err != nil {
		return nil, nil, nil, notFound(err, "human check", id)
	}
	p, err := loadPlan(tx, planID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, w := range p.Waves {
		for _, c := range w.HumanChecks {
			if c.ID == id {
				return p, w, c, nil
			}
		}
	}
	return nil, nil, nil, notFound(sql.ErrNoRows, "human check", id)
}
