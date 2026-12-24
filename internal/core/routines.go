package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // time zones must work on machines that lack them

	"github.com/robfig/cron/v3"
)

// Routine sends a prompt to an agent on a schedule. Agents pick it up in their
// normal loop; agenda does not start them.
type Routine struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Schedule  string    `json:"schedule"`
	Timezone  string    `json:"timezone"`
	Recipient string    `json:"to"`
	Prompt    string    `json:"prompt"`
	Paused    bool      `json:"paused"`
	CreatedBy string    `json:"created_by"`
	NextRun   time.Time `json:"next_run,omitzero"`
	Runs      []*Run    `json:"recent_runs"` // newest first
}

// Run statuses, besides those of the message a run sent.
const (
	RunSkipped = "skipped" // the previous run was still unacked
	RunSent    = "sent"
	RunRead    = "read"
	RunAcked   = "acked"
)

// Run is one time a routine came due or was started by hand.
type Run struct {
	DueAt     time.Time `json:"due_at"`
	Status    string    `json:"status"`
	MessageID int64     `json:"message_id,omitempty"`
	AckNote   string    `json:"ack_note,omitempty"`
}

// NewRoutine describes a routine to create.
type NewRoutine struct {
	Name     string `json:"name" jsonschema:"short, unique name"`
	Schedule string `json:"schedule" jsonschema:"five-field cron expression (minute hour day month weekday) such as '0 9 * * 1-5', or @daily, @hourly, @weekly, @every 2h"`
	Timezone string `json:"timezone,omitempty" jsonschema:"IANA name such as Europe/Paris; defaults to the configured zone"`
	To       string `json:"to" jsonschema:"the agent that should do it"`
	Prompt   string `json:"prompt" jsonschema:"what to do each time; it must stand alone, because the agent may remember nothing"`
}

// RoutineEdit changes a routine. Nil fields are left alone.
type RoutineEdit struct {
	Name     *string `json:"name,omitempty"`
	Schedule *string `json:"schedule,omitempty"`
	Timezone *string `json:"timezone,omitempty"`
	To       *string `json:"to,omitempty"`
	Prompt   *string `json:"prompt,omitempty"`
	Paused   *bool   `json:"paused,omitempty"`
}

// nextRun returns when a schedule is due after t.
func nextRun(schedule, timezone string, t time.Time) (time.Time, error) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, fmt.Errorf("timezone: %w", err)
	}
	if strings.Contains(schedule, "TZ=") {
		return time.Time{}, errors.New("schedule: give the time zone separately")
	}
	s, err := cron.ParseStandard(schedule)
	if err != nil {
		return time.Time{}, fmt.Errorf("schedule %q: %w", schedule, err)
	}
	if every, ok := s.(cron.ConstantDelaySchedule); ok && every.Delay < time.Minute {
		return time.Time{}, errors.New("schedule: at most once a minute")
	}
	next := s.Next(t.In(loc))
	if next.IsZero() {
		return next, fmt.Errorf("schedule %q never comes due", schedule)
	}
	return next, nil
}

func (r *Routine) validate() error {
	if err := errors.Join(required("name", &r.Name), required("schedule", &r.Schedule), required("timezone", &r.Timezone),
		required("to", &r.Recipient), required("prompt", &r.Prompt)); err != nil {
		return err
	}
	if err := validateAgent(r.Recipient); err != nil {
		return fmt.Errorf("to: a routine goes to one agent: %w", err)
	}
	return nil
}

// CreateRoutine schedules a new routine.
func (s *Store) CreateRoutine(ctx context.Context, actor string, n NewRoutine) (*Routine, error) {
	r := &Routine{Name: n.Name, Schedule: n.Schedule, Timezone: n.Timezone, Recipient: n.To, Prompt: n.Prompt, Runs: []*Run{}}
	if err := r.validate(); err != nil {
		return nil, err
	}
	now := s.now()
	next, err := nextRun(r.Schedule, r.Timezone, now)
	if err != nil {
		return nil, err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		if err := nameFree(tx, r.Name, 0); err != nil {
			return err
		}
		id, err := insert(tx, `INSERT INTO routines (name, schedule, timezone, recipient, prompt, created_by, created_at, next_run_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, r.Name, r.Schedule, r.Timezone, r.Recipient, r.Prompt, actor, now.UnixMilli(), next.UnixMilli())
		if err != nil {
			return err
		}
		r, err = loadRoutine(tx, id)
		return err
	})
	return r, err
}

// EditRoutine changes, pauses or resumes a routine.
func (s *Store) EditRoutine(ctx context.Context, id int64, e RoutineEdit) (r *Routine, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		if r, err = loadRoutine(tx, id); err != nil {
			return err
		}
		reschedule := e.Schedule != nil || e.Timezone != nil || e.Paused != nil && *e.Paused != r.Paused
		for _, f := range []struct {
			to   *string
			from *string
		}{{&r.Name, e.Name}, {&r.Schedule, e.Schedule}, {&r.Timezone, e.Timezone}, {&r.Recipient, e.To}, {&r.Prompt, e.Prompt}} {
			if f.from != nil {
				*f.to = *f.from
			}
		}
		if e.Paused != nil {
			r.Paused = *e.Paused
		}
		if err := errors.Join(r.validate(), nameFree(tx, r.Name, id)); err != nil {
			return err
		}
		if reschedule {
			// Checked even while paused, so a bad schedule is never stored.
			if r.NextRun, err = nextRun(r.Schedule, r.Timezone, s.now()); err != nil {
				return err
			}
		}
		var next any
		if !r.Paused {
			next = r.NextRun.UnixMilli()
		}
		if _, err := tx.Exec(`UPDATE routines SET name = ?, schedule = ?, timezone = ?, recipient = ?, prompt = ?, next_run_at = ? WHERE id = ?`,
			r.Name, r.Schedule, r.Timezone, r.Recipient, r.Prompt, next, id); err != nil {
			return err
		}
		r, err = loadRoutine(tx, id)
		return err
	})
	return r, err
}

// DeleteRoutine removes a routine and its run history. Messages it sent stay.
func (s *Store) DeleteRoutine(ctx context.Context, id int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var name string
		return notFound(tx.QueryRow("DELETE FROM routines WHERE id = ? RETURNING name", id).Scan(&name), "routine", id)
	})
}

// RunRoutine sends a routine's prompt now, whatever its schedule says.
func (s *Store) RunRoutine(ctx context.Context, id int64) (r *Routine, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		if r, err = loadRoutine(tx, id); err != nil {
			return err
		}
		if err := r.validate(); err != nil { // reminders to the person were possible once
			return err
		}
		if err := s.fire(tx, r, s.now(), r.Prompt); err != nil {
			return err
		}
		r, err = loadRoutine(tx, id)
		return err
	})
	return r, err
}

// FireDue sends every routine that has come due and returns how many it sent.
// Each routine fires at most once per call however late it is, so downtime
// never causes a burst. It takes the write lock before looking, so several
// schedulers cannot fire the same run.
func (s *Store) FireDue(ctx context.Context) (fired int, err error) {
	now := s.now()
	const due = "next_run_at <= ?"
	var found bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM routines WHERE "+due+")", now.UnixMilli()).Scan(&found); err != nil || !found {
		return 0, err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		list, err := loadRoutines(tx, due, now.UnixMilli())
		if err != nil {
			return err
		}
		for _, r := range list {
			var waiting bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM routine_runs JOIN messages m ON m.id = message_id
				WHERE routine_id = ? AND acked_at IS NULL)`, r.ID).Scan(&waiting); err != nil {
				return err
			}
			if waiting {
				if _, err := tx.Exec("INSERT INTO routine_runs (routine_id, due_at) VALUES (?, ?)", r.ID, r.NextRun.UnixMilli()); err != nil {
					return err
				}
			} else {
				prompt := r.Prompt
				if now.Sub(r.NextRun) > 5*time.Minute {
					prompt += "\n\n(This was due " + r.NextRun.Format("Mon 2 Jan 15:04 MST") + ", when agenda was not running.)"
				}
				if err := s.fire(tx, r, r.NextRun, prompt); err != nil {
					return err
				}
				fired++
			}
			next, err := nextRun(r.Schedule, r.Timezone, now)
			if err != nil {
				return fmt.Errorf("routine %d: %w", r.ID, err)
			}
			if _, err := tx.Exec("UPDATE routines SET next_run_at = ? WHERE id = ?", next.UnixMilli(), r.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return fired, err
}

func (s *Store) fire(tx *sql.Tx, r *Routine, due time.Time, prompt string) error {
	id, err := s.deliver(tx, &Message{Sender: System, Recipient: r.Recipient, Subject: "Routine: " + r.Name, Body: prompt})
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO routine_runs (routine_id, due_at, message_id) VALUES (?, ?, ?)", r.ID, due.UnixMilli(), id)
	return err
}

// Routines lists every routine with its latest runs, by name.
func (s *Store) Routines(ctx context.Context) (list []*Routine, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		list, err = loadRoutines(tx, "?", 1)
		return err
	})
	return list, err
}

// runHistory is how many runs are loaded with a routine.
const runHistory = 10

func loadRoutine(tx *sql.Tx, id int64) (*Routine, error) {
	list, err := loadRoutines(tx, "id = ?", id)
	if err == nil && len(list) == 0 {
		return nil, notFound(sql.ErrNoRows, "routine", id)
	}
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

func loadRoutines(tx *sql.Tx, where string, arg any) ([]*Routine, error) {
	list := []*Routine{}
	byID := map[int64]*Routine{}
	zones := map[int64]*time.Location{}
	err := query(tx, func(rows *sql.Rows) error {
		r := &Routine{Runs: []*Run{}}
		if err := rows.Scan(&r.ID, &r.Name, &r.Schedule, &r.Timezone, &r.Recipient, &r.Prompt, &r.CreatedBy, millis{&r.NextRun}); err != nil {
			return err
		}
		loc, err := time.LoadLocation(r.Timezone)
		if err != nil {
			return fmt.Errorf("routine %d: %w", r.ID, err)
		}
		if r.Paused = r.NextRun.IsZero(); !r.Paused {
			r.NextRun = r.NextRun.In(loc)
		}
		list, byID[r.ID], zones[r.ID] = append(list, r), r, loc
		return nil
	}, "SELECT id, name, schedule, timezone, recipient, prompt, created_by, next_run_at FROM routines WHERE "+where+" ORDER BY name", arg)
	if err != nil {
		return nil, err
	}
	err = query(tx, func(rows *sql.Rows) error {
		var id int64
		r := &Run{}
		if err := rows.Scan(&id, millis{&r.DueAt}, &r.MessageID, &r.Status, &r.AckNote); err != nil {
			return err
		}
		r.DueAt = r.DueAt.In(zones[id])
		byID[id].Runs = append(byID[id].Runs, r)
		return nil
	}, `SELECT routine_id, due_at, COALESCE(message_id, 0), CASE
			WHEN message_id IS NULL THEN 'skipped' WHEN acked_at IS NOT NULL THEN 'acked'
			WHEN read_at IS NOT NULL THEN 'read' ELSE 'sent' END, COALESCE(ack_note, '')
		FROM (SELECT *, ROW_NUMBER() OVER (PARTITION BY routine_id ORDER BY id DESC) AS n FROM routine_runs) r
		LEFT JOIN messages m ON m.id = r.message_id
		WHERE n <= `+fmt.Sprint(runHistory)+` AND routine_id IN (SELECT id FROM routines WHERE `+where+`) ORDER BY r.id DESC`, arg)
	return list, err
}

func nameFree(tx *sql.Tx, name string, except int64) error {
	var id int64
	err := tx.QueryRow("SELECT id FROM routines WHERE name = ? AND id <> ?", name, except).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("routine %d is already called %q", id, name)
}
