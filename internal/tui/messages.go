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
		return "read, not acked", yellow.Render(halfCircle)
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

// agents lists who has connected and what they hold.
type agents struct{}

func (agents) name() string  { return "Agents" }
func (agents) hints() string { return "" }

func (agents) empty(a *app) string {
	return "No agent has connected yet.\n\nConnect one to http://" + a.Addr + "/mcp"
}

func (agents) rows(a *app) []row {
	var rows []row
	for _, ag := range a.data.agents {
		mark, status := agentState(a, ag)
		holding, waiting := "", ""
		if n := len(ag.Stories); n > 0 {
			holding = "holding " + count(n, "story")
		}
		if ag.Waiting > 0 {
			waiting = count(ag.Waiting, "message") + " to ack"
		}
		rows = append(rows, row{key: "a" + ag.Name, mark: mark, title: oneLine(ag.Name),
			facts: dots(status, "seen "+ago(ag.LastSeen, a.now), holding, waiting, oneLine(ag.Program), oneLine(ag.Model))})
	}
	return rows
}

func agentState(a *app, ag *core.Agent) (mark, status string) {
	if !ag.LimitedUntil.IsZero() {
		return yellow.Render(halfCircle), limitedFact(a, ag.LimitedUntil)
	}
	if a.now.Sub(ag.LastSeen) < activeFor {
		return green.Render(disc), green.Render("active")
	}
	return dim.Render(circle), dim.Render("quiet")
}

func (agents) detail(a *app, key string, d *doc) {
	for _, ag := range a.data.agents {
		if "a"+ag.Name != key {
			continue
		}
		d.text(bold, ag.Name)
		mark, status := agentState(a, ag)
		d.facts(mark+" "+status, "seen "+ago(ag.LastSeen, a.now), count(ag.Waiting, "message")+" to ack", oneLine(ag.Program), oneLine(ag.Model))
		d.heading("Holding")
		if len(ag.Stories) == 0 {
			d.text(dim, "Nothing")
		}
		for _, s := range ag.Stories {
			d.text(plain, s)
		}
		if len(ag.Worked) > 0 {
			d.heading("Worked on before")
			for _, s := range ag.Worked {
				d.text(plain, s)
			}
		}
	}
}

func (agents) key(*app, string, string) tea.Cmd { return nil }
