package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// doc builds the wrapped lines of the details dialog.
type doc struct {
	width int
	lines []string
}

// heading starts a section, separated from what is above it.
func (d *doc) heading(s string) {
	if len(d.lines) > 0 {
		d.lines = append(d.lines, "")
	}
	d.lines = append(d.lines, heading.Render(s))
}

// text adds a styled, wrapped paragraph.
func (d *doc) text(style lipgloss.Style, s string) { d.item("", style, s) }

// item adds wrapped text behind a prefix, with later lines aligned to the
// first. The prefix may already be styled.
func (d *doc) item(prefix string, style lipgloss.Style, s string) {
	indent := ansi.StringWidth(prefix)
	for _, line := range strings.Split(ansi.Wrap(strings.TrimRight(clean(s), "\n "), max(1, d.width-indent), " "), "\n") {
		d.lines = append(d.lines, prefix+style.Render(line))
		prefix = strings.Repeat(" ", indent)
	}
}

// raw adds one line that is already styled.
func (d *doc) raw(s string) { d.lines = append(d.lines, s) }

// facts adds what dots joins, starting a new line at a dot when one is full.
func (d *doc) facts(parts ...string) {
	line := ""
	for _, p := range parts {
		next := dots(line, p)
		if line != "" && ansi.StringWidth(next) > d.width {
			d.raw(line)
			next = dots(p)
		}
		line = next
	}
	if line != "" {
		d.raw(line)
	}
}

// entry adds one thing of a list and its state. A single fact goes next to the
// title if there is room, and anything more goes under it.
func (d *doc) entry(mark, title string, facts ...string) {
	d.item(mark+" ", plain, title)
	facts = slices.DeleteFunc(facts, func(s string) bool { return strings.TrimSpace(s) == "" })
	if len(facts) == 1 {
		last := &d.lines[len(d.lines)-1]
		next := *last + dim.Render(dot+oneLine(facts[0]))
		if ansi.StringWidth(next) <= d.width {
			*last = next
			return
		}
	}
	if len(facts) > 0 {
		d.item("  ", dim, strings.Join(facts, dot))
	}
}

// section adds a heading and text, or nothing when there is no text.
func (d *doc) section(title, s string) {
	if strings.TrimSpace(s) != "" {
		d.heading(title)
		d.text(plain, s)
	}
}
