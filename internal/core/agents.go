package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Agent is anyone who has connected.
type Agent struct {
	Name     string    `json:"name"`
	Program  string    `json:"program,omitempty"`
	Model    string    `json:"model,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	Stories  []string  `json:"stories,omitempty"`
	// Worked lists the stories it worked on before, the latest first.
	Worked []string `json:"worked_on,omitempty"`
	// LimitedUntil is set while the agent is stopped by its usage limit.
	LimitedUntil time.Time `json:"limited_until,omitzero"`
}

var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// validateAgent checks that name can be the name of an agent.
func validateAgent(name string) error {
	if !agentName.MatchString(name) {
		return fmt.Errorf("agent name %q is not valid; use up to 63 lowercase letters, digits, dots, dashes or underscores", name)
	}
	if name == System || name == User {
		return fmt.Errorf("the name %q is reserved; choose another", name)
	}
	return nil
}

// Seen validates an agent's name and records that it is around.
func (s *Store) Seen(ctx context.Context, name string) error {
	if err := validateAgent(name); err != nil {
		return err
	}
	now := s.now()
	var last time.Time
	err := s.db.QueryRowContext(ctx, "SELECT last_seen FROM agents WHERE name = ?", name).Scan(millis{&last})
	if err == nil && now.Sub(last) < 5*time.Second {
		return nil // recent enough; do not take the write lock on every call
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO agents (name, first_seen, last_seen) VALUES (?1, ?2, ?2)
		ON CONFLICT (name) DO UPDATE SET last_seen = excluded.last_seen`, name, now.UnixMilli())
	return err
}

// Agents lists everyone who has connected, the most recently seen first.
func (s *Store) Agents(ctx context.Context) ([]*Agent, error) {
	agents := []*Agent{}
	err := s.read(ctx, func(tx *sql.Tx) error {
		byName := map[string]*Agent{}
		err := query(tx, func(r *sql.Rows) error {
			a := &Agent{}
			if err := r.Scan(&a.Name, millis{&a.LastSeen}, millis{&a.LimitedUntil}, &a.Program, &a.Model); err != nil {
				return err
			}
			agents, byName[a.Name] = append(agents, a), a
			return nil
		}, `SELECT name, last_seen,
			(SELECT MAX(limited_until) FROM windows WHERE agent = agents.name AND closed_at IS NULL),
			COALESCE(p.program, ''), COALESCE(p.model, '')
			FROM agents LEFT JOIN agent_profiles p USING (name) ORDER BY last_seen DESC, name`)
		if err != nil {
			return err
		}
		err = query(tx, func(r *sql.Rows) error {
			var id int64
			var name, title, status string
			if err := r.Scan(&id, &name, &title, &status); err != nil {
				return err
			}
			if a := byName[name]; a != nil {
				a.Stories = append(a.Stories, fmt.Sprintf("%d %s (%s)", id, title, status))
			}
			return nil
		}, `SELECT id, assignee, title, status FROM stories
			WHERE status IN ('in_progress', 'verifying', 'blocked') ORDER BY id`)
		if err != nil {
			return err
		}
		return query(tx, func(r *sql.Rows) error {
			var id int64
			var name, title, status string
			if err := r.Scan(&id, &name, &title, &status); err != nil {
				return err
			}
			if a := byName[name]; a != nil {
				a.Worked = append(a.Worked, fmt.Sprintf("%d %s (%s)", id, title, status))
			}
			return nil
		}, `SELECT s.id, a.actor, s.title, s.status FROM activity a JOIN stories s ON s.id = a.story_id
			WHERE `+worked+` AND NOT (s.assignee = a.actor AND s.status IN ('in_progress', 'verifying', 'blocked'))
			GROUP BY a.actor, s.id ORDER BY MAX(a.id) DESC`)
	})
	return agents, err
}
