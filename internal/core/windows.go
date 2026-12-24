package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Window is a terminal window that agenda opened for an agent to carry out one
// story.
type Window struct {
	ID       int64     `json:"id"`
	PlanID   int64     `json:"plan_id"`
	StoryID  int64     `json:"story_id"`
	Agent    string    `json:"agent"`
	Program  string    `json:"program"`
	Session  string    `json:"-"`
	Tab      string    `json:"-"`
	Block    string    `json:"-"`
	Label    string    `json:"-"`
	OpenedAt time.Time `json:"opened_at"`
	ClosedAt time.Time `json:"closed_at,omitzero"`
	// LimitedUntil is set while the agent is stopped by its usage limit, and
	// ResumedAt when agenda last sent it back to work.
	LimitedUntil time.Time `json:"limited_until,omitzero"`
	ResumedAt    time.Time `json:"-"`
}

// ReserveWindow claims a story for an agent that is about to be started, so
// that nobody else takes it meanwhile. The agent is named after the program and
// the story. At most limit unfinished stories may have a window.
func (s *Store) ReserveWindow(ctx context.Context, actor string, storyID int64, program string, limit int) (w *Window, b *Brief, err error) {
	agent := fmt.Sprintf("%s-%d", program, storyID)
	if !agentName.MatchString(agent) {
		return nil, nil, fmt.Errorf("%q cannot be used in an agent's name; use lowercase letters, digits, dots, dashes or underscores", program)
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		open, err := loadWindows(tx, "closed_at IS NULL")
		if err != nil {
			return err
		}
		for _, o := range open {
			if o.StoryID == storyID {
				return fmt.Errorf("story %d already has a window, with %s in it", storyID, o.Agent)
			}
		}
		var busy int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM windows w JOIN stories s ON s.id = w.story_id
			WHERE w.closed_at IS NULL AND s.status NOT IN ('done', 'cancelled')`).Scan(&busy); err != nil {
			return err
		}
		if busy >= limit {
			return fmt.Errorf("%d stories already have a window, which is the limit (launch.max)", busy)
		}
		// An agent whose window is gone cannot go on, so its story is free.
		var gone bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM windows w JOIN stories s ON s.id = w.story_id
			WHERE w.story_id = ? AND w.agent = s.assignee)`, storyID).Scan(&gone); err != nil {
			return err
		}
		opened := s.now() // before the claim, so that WindowFailed can tell it apart from older ones
		// The model is not known until the agent introduces itself.
		if err := s.setProfile(tx, agent, program, ""); err != nil {
			return err
		}
		if b, err = s.claim(tx, agent, storyID, gone); err != nil {
			return err
		}
		w = &Window{PlanID: b.PlanID, StoryID: storyID, Agent: agent, Program: program, OpenedAt: opened}
		w.ID, err = insert(tx, "INSERT INTO windows (plan_id, story_id, agent, program, opened_at) VALUES (?, ?, ?, ?, ?)",
			w.PlanID, w.StoryID, w.Agent, w.Program, w.OpenedAt.UnixMilli())
		if err != nil {
			return err
		}
		return s.log(tx, b.PlanID, storyID, actor, "window_opened", "Started "+agent+" in a new window")
	})
	return w, b, err
}

// WindowOpened records where a reserved window turned out to be.
func (s *Store) WindowOpened(ctx context.Context, w *Window) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE windows SET session = ?, tab = ?, block = ?, label = ? WHERE id = ?",
			w.Session, w.Tab, w.Block, w.Label, w.ID)
		return err
	})
}

// WindowFailed undoes a reservation whose window could not be opened.
func (s *Store) WindowFailed(ctx context.Context, w *Window, cause error) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM windows WHERE id = ?", w.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE stories SET status = 'todo', assignee = ''
			WHERE id = ? AND assignee = ? AND status = 'in_progress'`, w.StoryID, w.Agent); err != nil {
			return err
		}
		// The agent never ran, so it did not work on the story.
		if _, err := tx.Exec("DELETE FROM activity WHERE story_id = ? AND actor = ? AND kind = 'story_claimed' AND at >= ?",
			w.StoryID, w.Agent, w.OpenedAt.UnixMilli()); err != nil {
			return err
		}
		return s.log(tx, w.PlanID, w.StoryID, System, "window_failed", "Could not open the window: "+cause.Error())
	})
}

// WindowClosed records that a window is gone. If its story still needed the
// agent, the person is told.
func (s *Store) WindowClosed(ctx context.Context, w *Window) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE windows SET closed_at = ? WHERE id = ? AND closed_at IS NULL", s.now().UnixMilli(), w.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); n == 0 || err != nil {
			return err // another process noticed first
		}
		b, _, err := loadBrief(tx, w.StoryID)
		if err != nil {
			return err
		}
		if err := s.log(tx, w.PlanID, w.StoryID, System, "window_closed", "The window of "+w.Agent+" was closed"); err != nil {
			return err
		}
		if b.Story.Assignee != w.Agent || b.Story.Closed() || b.Story.Status == StoryBlocked {
			return nil
		}
		return s.notify(tx, w.PlanID, w.StoryID, fmt.Sprintf("Story %d lost its agent", w.StoryID),
			fmt.Sprintf("The window of %s was closed while %q was %s. Start the story again to go on.",
				w.Agent, b.Story.Title, b.Story.Status), User)
	})
}

// WindowLimited records that a window's agent ran into its usage limit.
func (s *Store) WindowLimited(ctx context.Context, w *Window, until time.Time) error {
	_, err := s.changeLimit(ctx, w, "UPDATE windows SET limited_until = ?1 WHERE id = ?2 AND limited_until IS NULL", until,
		"agent_limited", fmt.Sprintf("%s ran into its usage limit, until %s", w.Agent, until.Format("Jan 2 15:04")))
	return err
}

// WindowRecovered records that an agent got past its limit without agenda.
func (s *Store) WindowRecovered(ctx context.Context, w *Window) error {
	_, err := s.changeLimit(ctx, w, "UPDATE windows SET limited_until = NULL WHERE id = ?2 AND limited_until IS NOT NULL", time.Time{},
		"agent_recovered", w.Agent+" is past its usage limit")
	return err
}

// WindowResumed reports whether the caller is the one to send the agent back to
// work, so that two processes never both do it.
func (s *Store) WindowResumed(ctx context.Context, w *Window, now time.Time) (mine bool, err error) {
	return s.changeLimit(ctx, w, "UPDATE windows SET limited_until = NULL, resumed_at = ?1 WHERE id = ?2 AND limited_until IS NOT NULL", now,
		"agent_resumed", "Sent "+w.Agent+" back to work after its usage limit")
}

func (s *Store) changeLimit(ctx context.Context, w *Window, update string, at time.Time, kind, text string) (changed bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(update, at.UnixMilli(), w.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if changed = n > 0; err != nil || !changed {
			return err
		}
		return s.log(tx, w.PlanID, w.StoryID, System, kind, text)
	})
	return changed, err
}

// LabelWindow records a new label and reports whether it changed, so that only
// one process passes it on to the terminal.
func (s *Store) LabelWindow(ctx context.Context, id int64, label string) (changed bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE windows SET label = ? WHERE id = ? AND label <> ?", label, id, label)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		changed = n > 0
		return err
	})
	return changed, err
}

// Windows lists the open windows, oldest first.
func (s *Store) Windows(ctx context.Context) (list []*Window, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		list, err = loadWindows(tx, "closed_at IS NULL")
		return err
	})
	return list, err
}

func loadWindows(tx *sql.Tx, where string) ([]*Window, error) {
	list := []*Window{}
	err := query(tx, func(r *sql.Rows) error {
		w := &Window{}
		list = append(list, w)
		return r.Scan(&w.ID, &w.PlanID, &w.StoryID, &w.Agent, &w.Program, &w.Session, &w.Tab, &w.Block, &w.Label,
			millis{&w.OpenedAt}, millis{&w.ClosedAt}, millis{&w.LimitedUntil}, millis{&w.ResumedAt})
	}, `SELECT id, plan_id, story_id, agent, program, session, tab, block, label, opened_at, closed_at, limited_until, resumed_at
		FROM windows WHERE `+where+" ORDER BY id")
	return list, err
}

// SetPlanFolder records where the plan's work happens.
func (s *Store) SetPlanFolder(ctx context.Context, planID int64, folder string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE plans SET folder = ? WHERE id = ?", folder, planID); err != nil {
			return err
		}
		return s.log(tx, planID, 0, User, "folder_set", "Set the folder to "+folder)
	})
}

// ReadyStories lists the stories of a plan's open wave that nobody has started.
func (p *Plan) ReadyStories() []*Story {
	w := p.CurrentWave()
	if w == nil || p.Status != PlanActive {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(w.Stories), func(st *Story) bool { return st.Status != StoryTodo })
}

// PlanOf returns the plan that a story belongs to, and the story.
func (s *Store) PlanOf(ctx context.Context, storyID int64) (p *Plan, st *Story, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		id, err := planOfStory(tx, storyID)
		if err != nil {
			return err
		}
		if p, err = loadPlan(tx, id); err != nil {
			return err
		}
		for _, c := range p.waveOf(storyID).Stories {
			if c.ID == storyID {
				st = c
			}
		}
		if st == nil {
			return errors.New("the story is not in its plan")
		}
		return nil
	})
	return p, st, err
}
