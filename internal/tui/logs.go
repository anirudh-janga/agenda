package tui

import (
	"log/slog"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/logfile"
)

// logLimit bounds how many log entries are shown.
const logLimit = 500

// logs shows what the server has been doing, newest first.
type logs struct {
	problems bool // hide everything below a warning
}

func (*logs) name() string { return "Logs" }

func (s *logs) hints() string {
	if s.problems {
		return "f show: problems"
	}
	return "f show: all"
}

func (s *logs) empty(a *app) string {
	if len(a.data.logs) > 0 {
		return "No problems. Press f to see everything."
	}
	return "Nothing logged yet.\n\nWhat the server does appears here, such as every tool that an agent calls. It is kept in " + a.LogPath
}

func level(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return red.Render("error")
	case l >= slog.LevelWarn:
		return yellow.Render("warning")
	case l >= slog.LevelInfo:
		return blue.Render("info")
	}
	return dim.Render("debug")
}

func levelMark(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return red.Render(cross)
	case l >= slog.LevelWarn:
		return yellow.Render(exclamation)
	case l >= slog.LevelInfo:
		return blue.Render(disc)
	}
	return dim.Render(middleDot)
}

func (s *logs) rows(a *app) []row {
	var rows []row
	for _, e := range a.data.logs {
		if s.problems && e.Level < slog.LevelWarn {
			continue
		}
		at, format := e.Time.Local(), "15:04:05"
		if at.Format(dayFormat) != a.now.Local().Format(dayFormat) {
			format = "2 Jan 15:04:05"
		}
		title := []string{dim.Render(at.Format(format)), oneLine(e.Message)}
		for _, attr := range e.Attrs {
			title = append(title, dim.Render(oneLine(attr.Key)+"=")+oneLine(attr.Value))
		}
		rows = append(rows, row{key: e.Raw, mark: levelMark(e.Level),
			title: strings.Join(title, " "), facts: level(e.Level)})
	}
	return rows
}

const dayFormat = "2006-01-02"

func (*logs) entry(a *app, key string) *logfile.Entry {
	for i := range a.data.logs {
		if a.data.logs[i].Raw == key {
			return &a.data.logs[i]
		}
	}
	return nil
}

func (s *logs) detail(a *app, key string, d *doc) {
	e := s.entry(a, key)
	if e == nil {
		return
	}
	d.text(bold, e.Message)
	d.facts(levelMark(e.Level)+" "+level(e.Level), e.Time.Local().Format("Mon 2 Jan 15:04:05"), ago(e.Time, a.now))
	for _, attr := range e.Attrs {
		d.section(oneLine(attr.Key), attr.Value)
	}
}

func (s *logs) key(a *app, key, _ string) tea.Cmd {
	if key == "f" {
		s.problems = !s.problems
	}
	return nil
}
