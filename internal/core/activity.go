package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Activity is one entry in a plan's history.
type Activity struct {
	ID      int64     `json:"id"`
	PlanID  int64     `json:"plan_id"`
	StoryID int64     `json:"story_id,omitempty"`
	Actor   string    `json:"actor"`
	Program string    `json:"program,omitempty"`
	Model   string    `json:"model,omitempty"`
	Kind    string    `json:"kind"`
	Text    string    `json:"text"`
	At      time.Time `json:"at"`
}

// By names the actor and what is behind the name.
func (a *Activity) By() string { return attribution(a.Actor, a.Program, a.Model) }

// log records what actor did. A storyID of 0 means the plan as a whole.
func (s *Store) log(tx *sql.Tx, planID, storyID int64, actor, kind, text string) error {
	_, err := tx.Exec(`INSERT INTO activity (plan_id, story_id, actor, kind, text, at, program, model)
		VALUES (?1, NULLIF(?2, 0), ?3, ?4, ?5, ?6,
			COALESCE((SELECT program FROM agent_profiles WHERE name = ?3), ''),
			COALESCE((SELECT model FROM agent_profiles WHERE name = ?3), ''))`,
		planID, storyID, actor, kind, text, s.now().UnixMilli())
	return err
}

// PlanActivity returns a plan's latest activity, newest first.
func (s *Store) PlanActivity(ctx context.Context, planID int64, limit int) (list []*Activity, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		list, err = loadActivity(tx, "plan_id = ?", planID, limit)
		return err
	})
	return list, err
}

// StoryActivity returns a story's latest activity, newest first.
func (s *Store) StoryActivity(ctx context.Context, storyID int64, limit int) (list []*Activity, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		list, err = loadActivity(tx, "story_id = ?", storyID, limit)
		return err
	})
	return list, err
}

func loadActivity(tx *sql.Tx, where string, arg any, limit int) ([]*Activity, error) {
	list := []*Activity{}
	err := query(tx, func(r *sql.Rows) error {
		a := &Activity{}
		list = append(list, a)
		return r.Scan(&a.ID, &a.PlanID, &a.StoryID, &a.Actor, &a.Kind, &a.Text, millis{&a.At}, &a.Program, &a.Model)
	}, `SELECT id, plan_id, COALESCE(story_id, 0), actor, kind, text, at, program, model FROM activity
		WHERE `+where+` ORDER BY id DESC LIMIT ?`, arg, limit)
	return list, err
}

// jsonList encodes values for use with SQLite's json_each.
func jsonList[T any](values []T) string {
	b, err := json.Marshal(values)
	if err != nil {
		panic(err) // only called with strings and integers
	}
	return string(b)
}
