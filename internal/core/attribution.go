package core

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Contributor is an agent that worked on a story. An agent whose program or
// model changed along the way is listed once for each.
type Contributor struct {
	Agent   string `json:"agent"`
	Program string `json:"program,omitempty"`
	Model   string `json:"model,omitempty"`
	// Completed says that this agent handed in the result.
	Completed bool      `json:"completed,omitempty"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
}

// String names the agent and what is behind the name.
func (c Contributor) String() string { return attribution(c.Agent, c.Program, c.Model) }

func attribution(name, program, model string) string {
	var known []string
	for _, s := range []string{program, model} {
		if s != "" {
			known = append(known, s)
		}
	}
	if len(known) == 0 {
		return name
	}
	return name + " (" + strings.Join(known, ", ") + ")"
}

// worked picks the activity that is work on a story, rather than about it.
const worked = `(kind IN ('story_claimed', 'story_verifying', 'story_blocked', 'story_done')
	OR kind LIKE 'task_%' OR kind LIKE 'check_%') AND actor <> 'agenda'`

// Introduce records which program and model are behind an agent's name. It
// counts from now on, and for the stories the agent holds.
func (s *Store) Introduce(ctx context.Context, name, program, model string) error {
	if err := required("program", &program); err != nil {
		return err
	}
	if err := required("model", &model); err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := s.setProfile(tx, name, program, model); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE activity SET program = ?1, model = ?2 WHERE actor = ?3 AND model = ''
			AND story_id IN (SELECT id FROM stories WHERE assignee = ?3 AND status IN ('in_progress', 'blocked', 'verifying'))`,
			program, model, name)
		return err
	})
}

func (s *Store) setProfile(tx *sql.Tx, name, program, model string) error {
	_, err := tx.Exec(`INSERT INTO agent_profiles (name, program, model, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET program = excluded.program, model = excluded.model, updated_at = excluded.updated_at`,
		name, program, model, s.now().UnixMilli())
	return err
}

// askToIntroduce adds a reminder to a brief for an agent whose model is not
// known.
func askToIntroduce(tx *sql.Tx, agent string, b *Brief) error {
	var known bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM agent_profiles WHERE name = ? AND model <> '')", agent).Scan(&known); err != nil {
		return err
	}
	if !known {
		b.NextStep = "First call introduce_self with your program and model, so that your work is attributed.\n" + b.NextStep
	}
	return nil
}
