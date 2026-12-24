package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Everyone addresses a message to every agent seen recently.
const Everyone = "all"

// recentAgent is how long an agent counts as around for broadcasts.
const recentAgent = 7 * 24 * time.Hour

// inboxLimit bounds how many messages are handed over at once.
const inboxLimit = 50

// Message is one message to one recipient. A zero ReadAt means it was not
// delivered yet; a zero AckedAt means it will be delivered again.
//
// Messages are between agents, and agenda uses them to tell agents what
// happened. The person takes no part: what waits for them shows on the plan
// instead (see Plan.NeedsPerson).
type Message struct {
	ID        int64     `json:"id"`
	Sender    string    `json:"from"`
	Recipient string    `json:"to"`
	Subject   string    `json:"subject"`
	Body      string    `json:"body"`
	PlanID    int64     `json:"plan_id,omitempty"`
	StoryID   int64     `json:"story_id,omitempty"`
	ReplyTo   int64     `json:"reply_to,omitempty"`
	SentAt    time.Time `json:"sent_at"`
	ReadAt    time.Time `json:"read_at,omitzero"`
	AckedAt   time.Time `json:"acked_at,omitzero"`
	AckNote   string    `json:"ack_note,omitempty"`
}

// Agent is anyone who has connected.
type Agent struct {
	Name     string    `json:"name"`
	Program  string    `json:"program,omitempty"`
	Model    string    `json:"model,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	Waiting  int       `json:"unacked_messages"`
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
	if name == System || name == User || name == Everyone {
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
			if err := r.Scan(&a.Name, millis{&a.LastSeen}, &a.Waiting, millis{&a.LimitedUntil}, &a.Program, &a.Model); err != nil {
				return err
			}
			agents, byName[a.Name] = append(agents, a), a
			return nil
		}, `SELECT name, last_seen, (SELECT COUNT(*) FROM messages WHERE recipient = agents.name AND acked_at IS NULL),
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

// NewMessage describes a message to send.
type NewMessage struct {
	To      string `json:"to,omitempty" jsonschema:"an agent's name, 'agenda' for the system, or 'all' agents; may be left out when replying"`
	Subject string `json:"subject,omitempty" jsonschema:"short summary; may be left out when replying"`
	Body    string `json:"body" jsonschema:"the message; say what you need back, if anything"`
	StoryID int64  `json:"story_id,omitempty" jsonschema:"the story this is about"`
	ReplyTo int64  `json:"reply_to,omitempty" jsonschema:"ID of the message being answered"`
}

// Send delivers an agent's message to its recipient's inbox, or to several for
// "all". Messages to agenda are acked and answered at once.
func (s *Store) Send(ctx context.Context, sender string, n NewMessage) ([]*Message, error) {
	if err := validateAgent(sender); err != nil {
		return nil, fmt.Errorf("only agents send messages: %w", err)
	}
	if err := required("body", &n.Body); err != nil {
		return nil, err
	}
	var sent []*Message
	err := s.write(ctx, func(tx *sql.Tx) error {
		if n.ReplyTo != 0 {
			list, err := loadMessages(tx, "id = ?1 AND ?2 IN (sender, recipient)", 1, n.ReplyTo, sender)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return fmt.Errorf("there is no message %d to or from %s", n.ReplyTo, sender)
			}
			original := list[0]
			if n.To == "" {
				if n.To = original.Sender; n.To == sender {
					n.To = original.Recipient
				}
			}
			if n.Subject == "" {
				n.Subject = "Re: " + strings.TrimPrefix(original.Subject, "Re: ")
			}
			if n.StoryID == 0 {
				n.StoryID = original.StoryID
			}
		}
		if err := errors.Join(required("to", &n.To), required("subject", &n.Subject)); err != nil {
			return err
		}
		var planID int64
		if n.StoryID != 0 {
			var err error
			if planID, err = planOfStory(tx, n.StoryID); err != nil {
				return err
			}
		}

		to := []string{n.To}
		switch {
		case n.To == sender:
			return errors.New("a message to yourself would only come back to you; use a note instead")
		case n.To == Everyone:
			agents, err := s.recentAgents(tx)
			if err != nil {
				return err
			}
			to = slices.DeleteFunc(agents, func(name string) bool { return name == sender })
			if len(to) == 0 {
				return errors.New("nobody else is around to receive it")
			}
		case n.To == User:
			return errors.New("messages are only between agents; if you need the person, use block_story and say what you need")
		case n.To != System:
			if err := validateAgent(n.To); err != nil {
				return fmt.Errorf("to: %w", err)
			}
		}
		for _, name := range to {
			id, err := s.deliver(tx, &Message{Sender: sender, Recipient: name, Subject: n.Subject, Body: n.Body,
				PlanID: planID, StoryID: n.StoryID, ReplyTo: n.ReplyTo})
			if err != nil {
				return err
			}
			if name == System {
				if err := s.answer(tx, id, sender, n); err != nil {
					return err
				}
			}
			m, err := loadMessages(tx, "id = ?", 1, id)
			if err != nil {
				return err
			}
			sent = append(sent, m...)
		}
		return nil
	})
	return sent, err
}

// answer replies to a message sent to agenda itself.
func (s *Store) answer(tx *sql.Tx, id int64, sender string, n NewMessage) error {
	if _, err := tx.Exec("UPDATE messages SET read_at = ?1, acked_at = ?1 WHERE id = ?2", s.now().UnixMilli(), id); err != nil {
		return err
	}
	body := `I answer automatically. Send "status" for where every open plan stands. If you need the person, block your story and say what you need.`
	if strings.EqualFold(n.Subject, "status") || strings.EqualFold(n.Body, "status") {
		plans, err := loadPlans(tx, "status IN (?, 'draft', 'paused')", PlanActive)
		if err != nil {
			return err
		}
		lines := []string{fmt.Sprintf("%d open plans.", len(plans))}
		for _, p := range plans {
			closed, total := p.Progress()
			line := fmt.Sprintf("Plan %d %q is %s with %d of %d stories finished", p.ID, p.Title, p.Status, closed, total)
			if w := p.CurrentWave(); w != nil {
				line += fmt.Sprintf(", in wave %d %q", w.Position, w.Title)
			}
			lines = append(lines, line+".")
		}
		body = strings.Join(lines, "\n")
	}
	_, err := s.deliver(tx, &Message{Sender: System, Recipient: sender, Body: body, ReplyTo: id,
		Subject: "Re: " + strings.TrimPrefix(n.Subject, "Re: ")})
	return err
}

// notify sends a message from agenda, once to each distinct recipient.
func (s *Store) notify(tx *sql.Tx, planID, storyID int64, subject, body string, to ...string) error {
	return s.tell(tx, System, planID, storyID, subject, body, to...)
}

// tell sends a message from sender, once to each distinct other agent. Names
// may include the person, who can own plans but gets no messages.
func (s *Store) tell(tx *sql.Tx, sender string, planID, storyID int64, subject, body string, to ...string) error {
	sent := map[string]bool{"": true, System: true, User: true, sender: true}
	for _, name := range to {
		if sent[name] {
			continue
		}
		sent[name] = true
		if _, err := s.deliver(tx, &Message{Sender: sender, Recipient: name, Subject: subject, Body: body, PlanID: planID, StoryID: storyID}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) deliver(tx *sql.Tx, m *Message) (int64, error) {
	return insert(tx, `INSERT INTO messages (sender, recipient, subject, body, plan_id, story_id, reply_to, sent_at)
		VALUES (?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0), NULLIF(?, 0), ?)`,
		m.Sender, m.Recipient, m.Subject, m.Body, m.PlanID, m.StoryID, m.ReplyTo, s.now().UnixMilli())
}

func (s *Store) recentAgents(tx *sql.Tx) (names []string, err error) {
	err = query(tx, func(r *sql.Rows) error {
		var name string
		err := r.Scan(&name)
		names = append(names, name)
		return err
	}, "SELECT name FROM agents WHERE last_seen > ? ORDER BY name", s.now().Add(-recentAgent).UnixMilli())
	return names, err
}

// Inbox hands over the messages name has not acked, oldest first, and marks
// them read. With nothing waiting it blocks for up to wait. Messages come back
// on every call until they are acked.
func (s *Store) Inbox(ctx context.Context, name string, wait time.Duration) ([]*Message, error) {
	deadline := time.Now().Add(wait)
	for {
		var waiting bool
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM messages WHERE recipient = ? AND acked_at IS NULL)", name).Scan(&waiting); err != nil {
			return nil, err
		}
		if waiting {
			break
		}
		left := time.Until(deadline)
		if left <= 0 {
			return []*Message{}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(left, 500*time.Millisecond)):
		}
	}
	var list []*Message
	err := s.write(ctx, func(tx *sql.Tx) (err error) {
		if _, err = tx.Exec(`UPDATE messages SET read_at = ?1 WHERE read_at IS NULL AND id IN (
			SELECT id FROM messages WHERE recipient = ?2 AND acked_at IS NULL ORDER BY id LIMIT ?3)`,
			s.now().UnixMilli(), name, inboxLimit); err != nil {
			return err
		}
		list = []*Message{}
		return query(tx, scanMessage(&list), selectMessages+" WHERE recipient = ? AND acked_at IS NULL ORDER BY id LIMIT ?", name, inboxLimit)
	})
	return list, err
}

// Ack confirms that name has dealt with messages sent to it. Acking twice is
// harmless.
func (s *Store) Ack(ctx context.Context, name string, ids []int64, note string) error {
	if len(ids) == 0 {
		return errors.New("give at least one message ID")
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			res, err := tx.Exec(`UPDATE messages SET read_at = COALESCE(read_at, ?1), acked_at = COALESCE(acked_at, ?1),
				ack_note = CASE WHEN acked_at IS NULL THEN ?2 ELSE ack_note END WHERE id = ?3 AND recipient = ?4`,
				s.now().UnixMilli(), strings.TrimSpace(note), id, name)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				return fmt.Errorf("there is no message %d to %s; nothing was acked", id, name)
			}
		}
		return nil
	})
}

// Messages returns the latest messages, newest first. A name limits it to
// messages to and from that participant.
func (s *Store) Messages(ctx context.Context, name string, limit int) (list []*Message, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		list, err = loadMessages(tx, "?1 = '' OR ?1 IN (sender, recipient)", limit, name)
		return err
	})
	return list, err
}

const selectMessages = `SELECT id, sender, recipient, subject, body, COALESCE(plan_id, 0), COALESCE(story_id, 0),
	COALESCE(reply_to, 0), sent_at, read_at, acked_at, ack_note FROM messages`

func loadMessages(tx *sql.Tx, where string, limit int, args ...any) ([]*Message, error) {
	list := []*Message{}
	err := query(tx, scanMessage(&list), fmt.Sprintf("%s WHERE %s ORDER BY id DESC LIMIT %d", selectMessages, where, limit), args...)
	return list, err
}

func scanMessage(list *[]*Message) func(*sql.Rows) error {
	return func(r *sql.Rows) error {
		m := &Message{}
		*list = append(*list, m)
		return r.Scan(&m.ID, &m.Sender, &m.Recipient, &m.Subject, &m.Body, &m.PlanID, &m.StoryID,
			&m.ReplyTo, millis{&m.SentAt}, millis{&m.ReadAt}, millis{&m.AckedAt}, &m.AckNote)
	}
}
