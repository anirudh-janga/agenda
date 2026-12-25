package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// form is a small dialog: some one-line fields, then a longer text.
type form struct {
	title  string
	hint   string
	labels []string
	fields []textinput.Model
	// choices are what up and down go through in a field, by its index.
	choices map[int][]string
	// keys fill in the first field and submit, by the key. That field then
	// takes no other typing.
	keys   map[string]string
	body   textarea.Model
	short  bool // there are only fields, no body
	focus  int  // index into fields, or len(fields) for the body
	submit func(fields []string, body string) tea.Cmd
	// sending is set while a submission is under way. The form stays open
	// until it succeeds, so a refusal never loses what was typed.
	sending bool
}

func newForm(title, hint string, submit func([]string, string) tea.Cmd) *form {
	f := &form{title: title, hint: hint, body: textarea.New(), submit: submit}
	f.body.ShowLineNumbers = false
	f.body.Prompt = ""
	styles := f.body.Styles()
	styles.Focused.CursorLine = plain // its default assumes a dark background
	styles.Focused.Text, styles.Blurred.Text = plain, plain
	styles.Focused.Placeholder, styles.Blurred.Placeholder = dim, dim
	styles.Cursor.Color = accent
	f.body.SetStyles(styles)
	return f
}

func (f *form) field(label, value string) *form {
	in := textinput.New()
	in.Prompt = ""
	styles := in.Styles()
	styles.Focused.Text, styles.Blurred.Text = plain, plain
	styles.Cursor.Color = accent
	in.SetStyles(styles)
	in.SetValue(value)
	f.labels, f.fields = append(f.labels, label), append(f.fields, in)
	return f
}

// choice adds a field that offers values. Others can still be typed.
func (f *form) choice(label, value string, values []string) *form {
	if f.choices == nil {
		f.choices = map[int][]string{}
	}
	f.choices[len(f.fields)] = values
	return f.field(label, value)
}

// withoutBody leaves out the longer text.
func (f *form) withoutBody() *form {
	f.short = true
	return f
}

// choose puts the next or previous choice in the focused field.
func (f *form) choose(step int) {
	values, in := f.choices[f.focus], &f.fields[f.focus]
	i := slices.Index(values, strings.TrimSpace(in.Value()))
	if i < 0 && step < 0 {
		i = 0
	}
	in.SetValue(values[(i+step+len(values))%len(values)])
	in.CursorEnd()
}

// open focuses the first empty field, or the body.
func (f *form) open() (*form, tea.Cmd) {
	focus := len(f.fields)
	for i := len(f.fields) - 1; i >= 0; i-- {
		if f.fields[i].Value() == "" {
			focus = i
		}
	}
	return f.openAt(focus)
}

func (f *form) openAt(focus int) (*form, tea.Cmd) {
	f.focus = focus
	return f, f.refocus()
}

func (f *form) refocus() tea.Cmd {
	f.body.Blur()
	for i := range f.fields {
		f.fields[i].Blur()
	}
	if f.focus == len(f.fields) {
		return f.body.Focus()
	}
	return f.fields[f.focus].Focus()
}

// update handles a message and reports whether the user cancelled.
func (f *form) update(msg tea.Msg) (cancelled bool, cmd tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		n := len(f.fields) + 1
		if f.short {
			n--
		}
		switch key := k.String(); {
		case key == "esc":
			return true, nil
		case f.sending:
			return false, nil
		case key == "ctrl+s":
			f.sending = true
			var values []string
			for _, in := range f.fields {
				values = append(values, in.Value())
			}
			return false, f.submit(values, f.body.Value())
		case f.focus == 0 && len(f.keys) > 0 && k.Text != "":
			value := f.keys[k.Text]
			if value == "" {
				return false, nil
			}
			f.fields[0].SetValue(value)
			return f.update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		case (key == "up" || key == "down") && len(f.choices[f.focus]) > 0:
			step := 1
			if key == "up" {
				step = -1
			}
			f.choose(step)
			return false, nil
		case key == "tab", key == "enter" && f.focus < len(f.fields):
			f.focus = (f.focus + 1) % n
			return false, f.refocus()
		case key == "shift+tab":
			f.focus = (f.focus + n - 1) % n
			return false, f.refocus()
		}
	}
	if f.focus == len(f.fields) {
		f.body, cmd = f.body.Update(msg)
	} else {
		f.fields[f.focus], cmd = f.fields[f.focus].Update(msg)
	}
	return false, cmd
}

// The largest a form gets: lines short enough to read, and a body that scrolls
// rather than hide the list behind it.
const formWidth, formBody = 72, 6

// render draws the form at its own size, within width by height.
func (f *form) render(width, height int) string {
	width = min(width, formWidth)
	fixed := 2 + len(f.fields) // with the border
	if !f.short {
		fixed += 2 // a blank line and at least one of the body
	}
	var lines []string
	if f.hint != "" {
		d := doc{width: width - 4}
		d.text(dim, oneLine(f.hint))
		if fixed+len(d.lines)+1 > height { // the fields matter more
			d.lines = []string{dim.Render(oneLine(f.hint))}
		}
		lines = append(d.lines, "")
	}
	for i, label := range f.labels {
		f.fields[i].SetWidth(max(1, width-14))
		lines = append(lines, heading.Render(fit(label, 9))+f.fields[i].View())
	}
	if !f.short {
		lines = append(lines, "")
		f.body.SetWidth(max(1, width-4))
		f.body.SetHeight(max(1, min(formBody, height-2-len(lines))))
		lines = append(lines, strings.Split(f.body.View(), "\n")...)
	}
	return panel(f.title, pad(lines), width, min(height, len(lines)+2), true)
}
