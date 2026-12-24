package core

import (
	"context"
	"database/sql"
	"time"
)

// Tally counts the tool calls that have something in common.
type Tally struct {
	Name    string // the tool, the agent, or the day as YYYY-MM-DD
	Calls   int
	Refused int // of the calls, those that ended in an error
}

// Stats is what agenda counts that is not part of a plan.
type Stats struct {
	Calls   Tally   // all of them, without a name
	Since   string  // the first day with a call, or "" before that
	Tools   []Tally // most called first
	Callers []Tally // agents, the busiest first
	Days    []Tally // the latest days that had calls, newest first

	Sent    int // messages
	Unacked int // of those, the ones that nobody confirmed yet
}

// statsDays is how many days Stats lists.
const statsDays = 14

// CountCall records that agent called a tool, and whether it was refused.
func (s *Store) CountCall(ctx context.Context, agent, tool string, refused bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_calls (day, agent, tool, calls, refused) VALUES (?, ?, ?, 1, ?)
		ON CONFLICT (day, agent, tool) DO UPDATE SET calls = calls + 1, refused = refused + excluded.refused`,
		s.now().Local().Format(time.DateOnly), agent, tool, refused)
	return err
}

// Stats counts tool calls and messages.
func (s *Store) Stats(ctx context.Context) (*Stats, error) {
	st := &Stats{}
	err := s.read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow("SELECT COALESCE(SUM(calls), 0), COALESCE(SUM(refused), 0), COALESCE(MIN(day), '') FROM tool_calls").
			Scan(&st.Calls.Calls, &st.Calls.Refused, &st.Since)
		if err != nil {
			return err
		}
		if st.Tools, err = tallies(tx, "SELECT tool, SUM(calls) AS n, SUM(refused) FROM tool_calls GROUP BY tool ORDER BY n DESC, tool"); err != nil {
			return err
		}
		if st.Callers, err = tallies(tx, "SELECT agent, SUM(calls) AS n, SUM(refused) FROM tool_calls GROUP BY agent ORDER BY n DESC, agent"); err != nil {
			return err
		}
		if st.Days, err = tallies(tx, "SELECT day, SUM(calls), SUM(refused) FROM tool_calls GROUP BY day ORDER BY day DESC LIMIT ?", statsDays); err != nil {
			return err
		}
		return tx.QueryRow("SELECT COUNT(*), COUNT(*) FILTER (WHERE acked_at IS NULL) FROM messages").Scan(&st.Sent, &st.Unacked)
	})
	if err != nil {
		return nil, err
	}
	return st, nil
}

func tallies(tx *sql.Tx, q string, args ...any) (list []Tally, err error) {
	err = query(tx, func(r *sql.Rows) error {
		var t Tally
		err := r.Scan(&t.Name, &t.Calls, &t.Refused)
		list = append(list, t)
		return err
	}, q, args...)
	return list, err
}
