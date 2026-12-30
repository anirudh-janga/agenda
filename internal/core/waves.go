package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// WaveEdit changes a wave's title or goal. Nil fields are left alone.
type WaveEdit struct {
	Title *string `json:"title,omitempty" jsonschema:"new short name of the wave"`
	Goal  *string `json:"goal,omitempty" jsonschema:"new goal of the wave; empty clears it"`
}

// EditWave changes the title or goal of a wave.
func (s *Store) EditWave(ctx context.Context, actor string, waveID int64, e WaveEdit) (*Plan, error) {
	var changed []string
	if e.Title != nil {
		if err := required("title", e.Title); err != nil {
			return nil, err
		}
		changed = append(changed, "title")
	}
	if e.Goal != nil {
		*e.Goal = strings.TrimSpace(*e.Goal)
		changed = append(changed, "goal")
	}
	if len(changed) == 0 {
		return nil, errors.New("nothing to change")
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		planID, _, err := wavePlan(tx, waveID)
		if err != nil {
			return 0, err
		}
		if err := refusePlanEdit(tx, planID); err != nil {
			return 0, err
		}
		if _, err := tx.Exec("UPDATE waves SET title = COALESCE(?, title), goal = COALESCE(?, goal) WHERE id = ?",
			e.Title, e.Goal, waveID); err != nil {
			return 0, err
		}
		return planID, errors.Join(
			s.touchPlan(tx, planID),
			s.log(tx, planID, 0, actor, "wave_edited", fmt.Sprintf("Changed %s of wave %d", strings.Join(changed, ", "), waveID)))
	})
}

// MoveStories moves one or more stories to another wave in the same plan.
// Story IDs and codes do not change.
func (s *Store) MoveStories(ctx context.Context, actor string, storyIDs []int64, targetWaveID int64) (*Plan, error) {
	if len(storyIDs) == 0 {
		return nil, errors.New("at least one story_id is required")
	}
	unique := make([]int64, 0, len(storyIDs))
	seenID := map[int64]bool{}
	for _, id := range storyIDs {
		if !seenID[id] {
			seenID[id] = true
			unique = append(unique, id)
		}
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		planID, targetTitle, err := wavePlan(tx, targetWaveID)
		if err != nil {
			return 0, err
		}
		if err := refusePlanEdit(tx, planID); err != nil {
			return 0, err
		}
		wasValidating, err := validatingWaves(tx, planID)
		if err != nil {
			return 0, err
		}
		moved := 0
		for _, storyID := range unique {
			var storyPlanID, fromWaveID int64
			err := tx.QueryRow(`SELECT w.plan_id, s.wave_id FROM stories s JOIN waves w ON w.id = s.wave_id WHERE s.id = ?`, storyID).
				Scan(&storyPlanID, &fromWaveID)
			if err != nil {
				return 0, notFound(err, "story", storyID)
			}
			if storyPlanID != planID {
				return 0, fmt.Errorf("story %d belongs to plan %d, not plan %d", storyID, storyPlanID, planID)
			}
			if fromWaveID == targetWaveID {
				continue
			}
			if _, err := tx.Exec(`UPDATE stories SET wave_id = ?1,
				position = (SELECT COALESCE(MAX(position), 0) + 1 FROM stories WHERE wave_id = ?1)
				WHERE id = ?2`, targetWaveID, storyID); err != nil {
				return 0, err
			}
			if err := s.log(tx, planID, storyID, actor, "story_moved", fmt.Sprintf("Moved to wave %q", targetTitle)); err != nil {
				return 0, err
			}
			moved++
		}
		if moved == 0 {
			return planID, nil
		}
		if err := s.touchPlan(tx, planID); err != nil {
			return 0, err
		}
		return planID, s.checkNewlyValidating(tx, planID, wasValidating)
	})
}

// DeleteWave removes a wave from a plan and renumbers the remaining waves.
// When moveToWaveID is non-zero, all stories and human checks on waveID are
// moved into moveToWaveID before waveID is deleted. Without moveToWaveID, the
// wave must have no stories and no human checks. The last wave of a plan cannot
// be deleted.
func (s *Store) DeleteWave(ctx context.Context, actor string, waveID, moveToWaveID int64) (*Plan, error) {
	if moveToWaveID == waveID {
		return nil, errors.New("move_to_wave_id cannot be the wave being deleted")
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		planID, waveTitle, err := wavePlan(tx, waveID)
		if err != nil {
			return 0, err
		}
		if err := refusePlanEdit(tx, planID); err != nil {
			return 0, err
		}
		var waveCount int
		if err := tx.QueryRow("SELECT COUNT(*) FROM waves WHERE plan_id = ?", planID).Scan(&waveCount); err != nil {
			return 0, err
		}
		if waveCount <= 1 {
			return 0, fmt.Errorf("cannot delete the only wave of plan %d", planID)
		}
		wasValidating, err := validatingWaves(tx, planID)
		if err != nil {
			return 0, err
		}

		var storyIDs []int64
		if err := query(tx, func(r *sql.Rows) error {
			var id int64
			err := r.Scan(&id)
			storyIDs = append(storyIDs, id)
			return err
		}, "SELECT id FROM stories WHERE wave_id = ? ORDER BY position", waveID); err != nil {
			return 0, err
		}
		var checkIDs []int64
		if err := query(tx, func(r *sql.Rows) error {
			var id int64
			err := r.Scan(&id)
			checkIDs = append(checkIDs, id)
			return err
		}, "SELECT id FROM human_checks WHERE wave_id = ? ORDER BY position", waveID); err != nil {
			return 0, err
		}

		note := fmt.Sprintf("Deleted wave %q", waveTitle)
		if moveToWaveID == 0 {
			if len(storyIDs) > 0 || len(checkIDs) > 0 {
				return 0, fmt.Errorf("wave %d is not empty (%d stories, %d human checks); move them first or pass move_to_wave_id",
					waveID, len(storyIDs), len(checkIDs))
			}
		} else {
			targetPlanID, targetTitle, err := wavePlan(tx, moveToWaveID)
			if err != nil {
				return 0, err
			}
			if targetPlanID != planID {
				return 0, fmt.Errorf("wave %d belongs to plan %d, not plan %d", moveToWaveID, targetPlanID, planID)
			}
			for _, id := range storyIDs {
				if _, err := tx.Exec(`UPDATE stories SET wave_id = ?1,
					position = (SELECT COALESCE(MAX(position), 0) + 1 FROM stories WHERE wave_id = ?1)
					WHERE id = ?2`, moveToWaveID, id); err != nil {
					return 0, err
				}
			}
			for _, id := range checkIDs {
				if _, err := tx.Exec(`UPDATE human_checks SET wave_id = ?1,
					position = (SELECT COALESCE(MAX(position), 0) + 1 FROM human_checks WHERE wave_id = ?1)
					WHERE id = ?2`, moveToWaveID, id); err != nil {
					return 0, err
				}
			}
			note = fmt.Sprintf("Merged wave %q into %q and deleted it", waveTitle, targetTitle)
		}

		if _, err := tx.Exec("DELETE FROM waves WHERE id = ?", waveID); err != nil {
			return 0, err
		}
		if err := renumberWaves(tx, planID); err != nil {
			return 0, err
		}
		if err := errors.Join(s.touchPlan(tx, planID), s.log(tx, planID, 0, actor, "wave_deleted", note)); err != nil {
			return 0, err
		}
		return planID, s.checkNewlyValidating(tx, planID, wasValidating)
	})
}

func wavePlan(tx *sql.Tx, waveID int64) (planID int64, title string, err error) {
	err = tx.QueryRow("SELECT plan_id, title FROM waves WHERE id = ?", waveID).Scan(&planID, &title)
	return planID, title, notFound(err, "wave", waveID)
}

func refusePlanEdit(tx *sql.Tx, planID int64) error {
	status, err := planStatus(tx, planID)
	if err != nil {
		return err
	}
	if err := refuseUnderReview(tx, planID); err != nil {
		return err
	}
	if status == PlanArchived {
		return fmt.Errorf("plan %d is archived", planID)
	}
	return nil
}

// renumberWaves compacts wave positions to 1..N in their current order.
// Updating in ascending position order avoids UNIQUE(plan_id, position)
// collisions because each wave only moves to a lower position.
func renumberWaves(tx *sql.Tx, planID int64) error {
	type pos struct {
		id  int64
		old int
	}
	var waves []pos
	if err := query(tx, func(r *sql.Rows) error {
		var p pos
		err := r.Scan(&p.id, &p.old)
		waves = append(waves, p)
		return err
	}, "SELECT id, position FROM waves WHERE plan_id = ? ORDER BY position", planID); err != nil {
		return err
	}
	for i, w := range waves {
		if want := i + 1; w.old != want {
			if _, err := tx.Exec("UPDATE waves SET position = ? WHERE id = ?", want, w.id); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatingWaves(tx *sql.Tx, planID int64) (map[int64]bool, error) {
	p, err := loadPlan(tx, planID)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, w := range p.Waves {
		if p.State(w) == WaveValidating {
			out[w.ID] = true
		}
	}
	return out, nil
}

func (s *Store) checkNewlyValidating(tx *sql.Tx, planID int64, wasValidating map[int64]bool) error {
	p, err := loadPlan(tx, planID)
	if err != nil {
		return err
	}
	if p.Status != PlanActive {
		return nil
	}
	if w := p.CurrentWave(); w != nil && p.State(w) == WaveValidating && !wasValidating[w.ID] {
		return s.readyForPerson(tx, p, w)
	}
	return nil
}
