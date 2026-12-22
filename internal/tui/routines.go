package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

const routineKey = 'r'

// routines lists recurring work and what came of it.
type routines struct{}

func (routines) name() string  { return "Routines" }
func (routines) hints() string { return "p pause or resume  x run now" }

func (routines) empty(*app) string {
	return "No routines yet.\n\nA routine sends a prompt to an agent, or a reminder to you, on a schedule. Ask an agent to create one, for example: \"Every weekday at 9, review my open plans and message me the next step.\""
}

func (routines) rows(a *app) []row {
	var rows []row
	for _, r := range a.data.routines {
		mark, next := blue.Render("●"), until(r.NextRun, a.now)
		if r.Paused {
			mark, next = yellow.Render("‖"), "paused"
		}
		rows = append(rows, row{key: makeKey(routineKey, r.ID),
			left:  mark + " " + oneLine(r.Name) + dim.Render(" → ") + cyan.Render(oneLine(r.Recipient)),
			right: dim.Render(next)})
	}
	return rows
}

func (a *app) routine(key string) *core.Routine {
	_, id := parseKey(key)
	for _, r := range a.data.routines {
		if r.ID == id {
			return r
		}
	}
	return nil
}

var runLooks = map[string]look{
	core.RunSent:    {"○", plain},
	core.RunRead:    {"◐", yellow},
	core.RunAcked:   {"✓", green},
	core.RunSkipped: {"–", dim},
}

func (routines) detail(a *app, key string, d *doc) {
	r := a.routine(key)
	if r == nil {
		return
	}
	d.text(bold, r.Name)
	if r.Paused {
		d.text(yellow, "‖ paused")
	} else {
		d.text(blue, "● next "+r.NextRun.Format("Mon 2 Jan 15:04 MST")+", "+until(r.NextRun, a.now))
	}
	d.heading("Schedule")
	d.text(plain, r.Schedule+"  "+r.Timezone)
	d.section("Sent to", r.Recipient)
	d.section("Prompt", r.Prompt)
	d.heading("Latest runs")
	if len(r.Runs) == 0 {
		d.text(dim, "None yet")
	}
	for _, run := range r.Runs {
		text := run.DueAt.Format("2 Jan 15:04") + "  " + run.Status
		if run.Status == core.RunSkipped {
			text += ", the one before was not acked"
		}
		if run.AckNote != "" {
			text += ": " + run.AckNote
		}
		l := runLooks[run.Status]
		d.item(l.style.Render(l.glyph)+" ", plain, text)
	}
	d.text(dim, fmt.Sprintf("\nCreated by %s", r.CreatedBy))
}

func (routines) key(a *app, key, selected string) tea.Cmd {
	r := a.routine(selected)
	if r == nil {
		return nil
	}
	switch key {
	case "p":
		paused, what := !r.Paused, "Paused"
		if !paused {
			what = "Resumed"
		}
		return a.do(what+" "+strings.TrimSpace(r.Name), func() error {
			_, err := a.Store.EditRoutine(a.ctx, r.ID, core.RoutineEdit{Paused: &paused})
			return err
		})
	case "x":
		return a.do("Sent to "+r.Recipient, func() error {
			_, err := a.Store.RunRoutine(a.ctx, r.ID)
			return err
		})
	}
	return nil
}
