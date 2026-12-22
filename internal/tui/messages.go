package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

const messageKey = 'm'

// messages lists everything said between agents, agenda and the user.
type messages struct{}

func (messages) name() string { return "Messages" }

func (messages) hints() string { return "c compose  r reply  a ack" }

func (messages) empty(*app) string {
	return "No messages yet.\n\nPress c to write to an agent. It will find the message the next time it checks its inbox."
}

// needsYou reports whether the user still has to ack a message.
func needsYou(m *core.Message) bool { return m.Recipient == core.User && m.AckedAt.IsZero() }

func (a *app) waiting() (n int) {
	for _, m := range a.data.messages {
		if needsYou(m) {
			n++
		}
	}
	return n
}

func delivery(m *core.Message) (state, mark string) {
	switch {
	case !m.AckedAt.IsZero():
		return "acked", green.Render("✓")
	case !m.ReadAt.IsZero():
		return "read, not acked", yellow.Render("◐")
	}
	return "sent, not read", plain.Render("○")
}

func (messages) rows(a *app) []row {
	// What waits for the user comes first, then everything else by age.
	list := slices.Clone(a.data.messages)
	slices.SortStableFunc(list, func(x, y *core.Message) int {
		if needsYou(x) == needsYou(y) {
			return 0
		}
		if needsYou(x) {
			return -1
		}
		return 1
	})
	var rows []row
	for _, m := range list {
		_, mark := delivery(m)
		style := plain
		if needsYou(m) {
			style = bold
		}
		rows = append(rows, row{key: makeKey(messageKey, m.ID),
			left:  mark + " " + cyan.Render(oneLine(m.Sender)) + dim.Render(" → ") + cyan.Render(oneLine(m.Recipient)) + "  " + style.Render(oneLine(m.Subject)),
			right: dim.Render(ago(m.SentAt, a.now))})
	}
	return rows
}

func (a *app) message(key string) *core.Message {
	_, id := parseKey(key)
	for _, m := range a.data.messages {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func (messages) detail(a *app, key string, d *doc) {
	m := a.message(key)
	if m == nil {
		return
	}
	state, mark := delivery(m)
	d.text(bold, m.Subject)
	d.raw(cyan.Render(oneLine(m.Sender)) + dim.Render(" → ") + cyan.Render(oneLine(m.Recipient)) + dim.Render("  "+ago(m.SentAt, a.now)))
	d.raw(mark + " " + state)
	if m.StoryID != 0 {
		d.text(dim, fmt.Sprintf("About story %d", m.StoryID))
	}
	d.raw("")
	d.text(plain, m.Body)
	d.section("Ack note", m.AckNote)
	if needsYou(m) {
		d.text(yellow, "\nPress a to ack or r to reply.")
	}
}

func (messages) key(a *app, key, selected string) tea.Cmd {
	m := a.message(selected)
	switch key {
	case "c":
		return a.compose("", nil)
	case "r":
		if m == nil {
			break
		}
		to := m.Sender
		if to == core.User {
			to = m.Recipient
		}
		if m.Sender != core.User && m.Recipient != core.User {
			// Overheard rather than received, so it is a new message.
			return a.compose(to, nil)
		}
		return a.compose(to, m)
	case "a":
		if m == nil || !needsYou(m) {
			return a.say("Only messages to you that are not acked yet can be acked.")
		}
		return a.do("Acked", func() error { return a.Store.Ack(a.ctx, core.User, []int64{m.ID}, "") })
	}
	return nil
}

// compose opens a form for a new message, or for a reply when re is given.
// Replying also acks the original.
func (a *app) compose(to string, re *core.Message) tea.Cmd {
	var names []string
	for _, ag := range a.data.agents {
		names = append(names, ag.Name)
	}
	title, subject := "New message", ""
	if re != nil {
		title, subject = "Reply", "Re: "+strings.TrimPrefix(oneLine(re.Subject), "Re: ")
	}
	hint := "Write to all"
	if len(names) > 0 {
		hint = "Agents: " + strings.Join(names, ", ") + ", or all"
	}
	f := newForm(title, hint, func(fields []string, body string) tea.Cmd {
		n := core.NewMessage{To: strings.TrimSpace(fields[0]), Subject: fields[1], Body: body}
		return a.do("Sent", func() error {
			if re != nil {
				n.ReplyTo = re.ID
			}
			if _, err := a.Store.Send(a.ctx, core.User, n); err != nil {
				return err
			}
			if re != nil && needsYou(re) {
				return a.Store.Ack(a.ctx, core.User, []int64{re.ID}, "replied")
			}
			return nil
		})
	})
	var cmd tea.Cmd
	a.form, cmd = f.field("To", to).field("Subject", subject).open()
	return cmd
}

// agents lists who has connected and what they hold.
type agents struct{}

func (agents) name() string  { return "Agents" }
func (agents) hints() string { return "c write to this agent" }

func (agents) empty(a *app) string {
	return "No agent has connected yet.\n\nStart the server with \"agenda serve\" and connect one to http://" + a.Addr + "/mcp"
}

func (agents) rows(a *app) []row {
	var rows []row
	for _, ag := range a.data.agents {
		mark := dim.Render("○")
		if a.now.Sub(ag.LastSeen) < activeFor {
			mark = green.Render("●")
		}
		rows = append(rows, row{key: "a" + ag.Name, left: mark + " " + oneLine(ag.Name), right: dim.Render(ago(ag.LastSeen, a.now))})
	}
	return rows
}

func (agents) detail(a *app, key string, d *doc) {
	for _, ag := range a.data.agents {
		if "a"+ag.Name != key {
			continue
		}
		d.text(bold, ag.Name)
		d.text(dim, "Last seen "+ago(ag.LastSeen, a.now))
		d.raw(fmt.Sprintf("%d messages waiting for an ack", ag.Waiting))
		d.heading("Holding")
		if len(ag.Stories) == 0 {
			d.text(dim, "Nothing")
		}
		for _, s := range ag.Stories {
			d.text(plain, s)
		}
	}
}

func (agents) key(a *app, key, selected string) tea.Cmd {
	if key == "c" {
		return a.compose(strings.TrimPrefix(selected, "a"), nil)
	}
	return nil
}
