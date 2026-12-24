package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anirudh-janga/agenda/internal/core"
)

// palette is the colors that carry meaning. Everything else uses the
// terminal's own text color.
type palette struct {
	red, green, yellow, blue, magenta, cyan, dim, onAccent color.Color
}

var (
	// The terminal's own colors, so agenda follows the user's theme.
	darkPalette = palette{lipgloss.Red, lipgloss.Green, lipgloss.Yellow, lipgloss.Blue,
		lipgloss.Magenta, lipgloss.Cyan, lipgloss.BrightBlack, lipgloss.Black}

	// Light themes often keep yellow, cyan and gray too pale to read as text,
	// so on a light background agenda brings its own.
	lightPalette = palette{lipgloss.Color("#b42318"), lipgloss.Color("#1a7f37"), lipgloss.Color("#8a5a00"),
		lipgloss.Color("#0550ae"), lipgloss.Color("#7d3fc4"), lipgloss.Color("#0b6e82"),
		lipgloss.Color("#5f6672"), lipgloss.Color("#ffffff")}
)

var (
	plain = lipgloss.NewStyle()
	bold  = lipgloss.NewStyle().Bold(true)

	red, green, yellow, blue, magenta, cyan, dim, heading, badge lipgloss.Style

	// looks maps every status in core to how it is drawn, and runLooks does so
	// for the runs of a routine.
	looks, runLooks map[string]look

	accent color.Color
)

func init() { use(darkPalette) }

// use sets the colors of everything drawn from now on. Only the update loop
// may call it, because drawing reads them.
func use(p palette) {
	text := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	red, green, yellow, blue = text(p.red), text(p.green), text(p.yellow), text(p.blue)
	magenta, cyan, dim = text(p.magenta), text(p.cyan), text(p.dim)
	accent = p.cyan
	heading = cyan.Bold(true)
	badge = text(p.onAccent).Bold(true).Background(p.cyan)
	looks = statusLooks()
	runLooks = map[string]look{
		core.RunSent:    {circle, plain},
		core.RunRead:    {halfCircle, yellow},
		core.RunAcked:   {tick, green},
		core.RunSkipped: {dash, dim},
	}
}

type look struct {
	glyph string
	style lipgloss.Style
}

func statusLooks() map[string]look {
	return map[string]look{
		core.PlanDraft:    {dottedCircle, magenta},
		core.PlanActive:   {disc, blue},
		core.PlanPaused:   {doubleBar, yellow},
		core.PlanDone:     {tick, green}, // also stories and tasks
		core.PlanArchived: {square, dim},

		core.WaveLocked:     {middleDot, dim},
		core.WaveOpen:       {diamond, blue},
		core.WaveFinished:   {tick, green},
		core.WaveValidating: {bullseye, yellow},

		core.StoryTodo:       {circle, plain}, // also tasks
		core.StoryInProgress: {halfCircle, yellow},
		core.StoryBlocked:    {cross, red},
		core.StoryVerifying:  {bullseye, magenta},
		core.StoryCancelled:  {dash, dim},

		core.CheckPending: {circle, dim},
		core.CheckPassed:  {tick, green},
		core.CheckFailed:  {cross, red},

		core.TaskDoing:   {halfCircle, yellow},
		core.TaskSkipped: {dash, dim},
	}
}

func glyph(status string) string {
	l := looks[status]
	return l.style.Render(l.glyph)
}

// word is a status as people write it.
func word(status string) string {
	switch status {
	case core.StoryTodo:
		return "to do"
	case core.WaveValidating:
		return "waiting for you"
	}
	return strings.ReplaceAll(status, "_", " ")
}

// state is a status in its color.
func state(status string) string { return looks[status].style.Render(word(status)) }

const dot = " · "

// dots joins the parts that are not empty. Parts without a style are dimmed.
func dots(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p == "" {
			continue
		}
		if ansi.Strip(p) == p {
			p = dim.Render(p)
		}
		out = append(out, p)
	}
	return strings.Join(out, dim.Render(dot))
}

// count is a number of things: "1 task", "2 tasks".
func count(n int, thing string) string {
	if n != 1 {
		if stem, ok := strings.CutSuffix(thing, "y"); ok {
			thing = stem + "ie"
		}
		thing += "s"
	}
	return fmt.Sprintf("%d %s", n, thing)
}

// clean makes text written by agents safe to draw: no escape sequences or
// control characters that could move the cursor or restyle the screen.
func clean(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && (r < ' ' || r >= 0x7f && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}

// oneLine is clean text with line breaks folded away.
func oneLine(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

func ago(t, now time.Time) string {
	switch d := now.Sub(t); {
	case t.IsZero():
		return "never"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return t.Local().Format("2 Jan 2006")
}

// until says how far off a time is.
func until(t, now time.Time) string {
	switch d := t.Sub(now); {
	case d <= 0:
		return "due"
	case d < time.Minute:
		return "in under 1m"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("in %dh", int(d.Hours()))
	default:
		return fmt.Sprintf("in %dd", int(d.Hours()/24))
	}
}

// bar draws progress as a short line of blocks.
func bar(done, total, width int) string {
	if total == 0 {
		return ""
	}
	full := done * width / total
	return green.Render(strings.Repeat("━", full)) + dim.Render(strings.Repeat("━", width-full))
}

// fit cuts or pads s to exactly width cells.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

// spread puts left and right at the two ends of a line. Left gives way first.
func spread(left, right string, width int) string {
	if right == "" {
		return fit(left, width)
	}
	return fit(fit(left, width-ansi.StringWidth(right)-1)+" "+right, width)
}

// panel draws lines inside a titled border, exactly width by height.
func panel(title string, lines []string, width, height int, focused bool) string {
	edge := dim
	if focused {
		edge = cyan
	}
	inner := max(0, width-2)
	title = ansi.Truncate(" "+title+" ", max(0, inner-1), "…")
	var b strings.Builder
	b.WriteString(edge.Render("╭─") + bold.Render(title) +
		edge.Render(strings.Repeat("─", max(0, inner-1-ansi.StringWidth(title)))+"╮"))
	for i := range height - 2 {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		b.WriteString("\n" + edge.Render("│") + fit(line, inner) + edge.Render("│"))
	}
	b.WriteString("\n" + edge.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return b.String()
}
