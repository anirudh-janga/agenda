package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

const messageKey = 'm'

// messages lists what agents, and agenda, say to agents. The user only reads it.
type messages struct{}

func (messages) name() string { return "Messages" }

func (messages) hints() string { return "" }

func (messages) empty(*app) string {
	return "No messages yet.\n\nAgents write to each other here. What needs you is marked under Plans."
}

func delivery(m *core.Message) (state, mark string) {
	switch {
	case !m.AckedAt.IsZero():
		return "acked", green.Render(tick)
	case !m.ReadAt.IsZero():
		return "read, not acked", yellow.Render(disc)
	}
	return "sent, not read", plain.Render(circle)
}

func (messages) rows(a *app) []row {
	var rows []row
	for _, m := range a.data.messages {
		status, mark := delivery(m)
		rows = append(rows, row{key: makeKey(messageKey, m.ID),
			mark: mark, title: oneLine(m.Subject),
			facts: dots(route(m), status, ago(m.SentAt, a.now))})
	}
	return rows
}

// route is who wrote to whom.
func route(m *core.Message) string {
	return cyan.Render(oneLine(m.Sender)) + dim.Render(" → ") + cyan.Render(oneLine(m.Recipient))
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
	status, mark := delivery(m)
	about := ""
	if m.StoryID != 0 {
		about = fmt.Sprintf("about story %d", m.StoryID)
	}
	d.text(bold, m.Subject)
	d.facts(route(m), mark+" "+status, ago(m.SentAt, a.now), about)
	d.raw("")
	d.text(plain, m.Body)
	d.section("Ack note", m.AckNote)
}

func (messages) key(*app, string, string) tea.Cmd { return nil }
