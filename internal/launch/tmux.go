package launch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/anirudh-janga/agenda/internal/core"
)

// tmux is the path of the tmux command. A window is recorded as
//
//	Session  the socket of its server, as agendas may run inside different ones
//	Tab      the window's ID
//	Block    the pane's ID and when its server started, as a new server counts
//	         from zero again
type tmux string

const (
	paneFormat   = "#{pane_id}@#{start_time}"
	openedFormat = "#{window_id} " + paneFormat + " #{socket_path}" // the path may contain spaces
)

// settle is how long an agent gets to take in a key or pasted text. Agents
// treat an enter that arrives together with text as part of the text.
const settle = 300 * time.Millisecond

var (
	errNoServer  = errors.New("no tmux server is running")
	errDuplicate = errors.New("the tmux session already exists")
)

// InTmux reports whether agenda runs in tmux. Agents can then get windows in
// the same session.
func InTmux() bool { return os.Getenv("TMUX") != "" }

// SessionName is the session that holds the windows of a plan when they do not
// go into the one that agenda runs in. It does not start with "agenda": tmux
// also finds sessions by the start of their name, and people call their own
// session that.
func SessionName(planID int64) string { return fmt.Sprintf("plan-%d", planID) }

// run calls tmux. Without a socket, tmux picks the server: the one that agenda
// runs in, or else the default one.
func (t tmux) run(ctx context.Context, socket string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	full := []string{"-u"} // or tmux replaces what is not ASCII when no locale is set
	if socket != "" {
		full = append(full, "-S", socket)
	}
	for _, a := range args {
		// tmux ends a command at an argument that ends in a semicolon.
		if before, found := strings.CutSuffix(a, ";"); found {
			a = before + `\;`
		}
		full = append(full, a)
	}
	cmd := exec.CommandContext(ctx, string(t), full...)
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return string(out), nil
	}
	what := strings.TrimSpace(stderr.String())
	switch {
	case strings.HasPrefix(what, "no server running"),
		strings.HasPrefix(what, "error connecting to") && strings.Contains(what, "No such file or directory"):
		return "", errNoServer
	case strings.HasPrefix(what, "duplicate session"):
		return "", errDuplicate
	case what == "":
		what = err.Error()
	}
	return "", fmt.Errorf("tmux %s: %s", args[0], what)
}

// open runs command in a new window and fills in where w ended up. The window
// goes into the named session, which is created if needed. Without a name, it
// goes into the session that agenda runs in. It does not take the focus from
// what the person is doing.
func (t tmux) open(ctx context.Context, session string, w *core.Window, folder string, command []string) error {
	// With several arguments, tmux runs the command without a shell.
	rest := append([]string{"-P", "-F", openedFormat, "-n", windowName(w.Label), "-c", literal(folder), "--"}, command...)
	addTo := func(session string) (string, error) {
		return t.run(ctx, "", append([]string{"new-window", "-d", "-t", session + ":"}, rest...)...)
	}
	var out string
	var err error
	if session == "" {
		var current string
		if current, err = t.current(ctx); err == nil {
			out, err = addTo(current)
		}
	} else {
		out, err = t.run(ctx, "", append([]string{"new-session", "-d", "-x", "200", "-y", "50", "-s", session}, rest...)...)
		if errors.Is(err, errDuplicate) {
			out, err = addTo("=" + session)
		}
	}
	if err != nil {
		return err
	}
	parts := strings.SplitN(strings.TrimRight(out, "\n"), " ", 3)
	if len(parts) != 3 || !strings.HasPrefix(parts[1], "%") {
		return fmt.Errorf("tmux: unexpected answer %q", out)
	}
	w.Terminal = core.TerminalTmux
	w.Tab, w.Block, w.Session = parts[0], parts[1], parts[2]
	return nil
}

// current returns the ID of the session that agenda runs in.
func (t tmux) current(ctx context.Context) (string, error) {
	args := []string{"display-message", "-p"}
	if own := os.Getenv("TMUX_PANE"); own != "" {
		args = append(args, "-t", own)
	}
	out, err := t.run(ctx, "", append(args, "#{session_id}")...)
	return strings.TrimSpace(out), err
}

// literal keeps tmux from expanding formats in an argument. One of them,
// "#(...)", runs a shell command.
func literal(s string) string { return strings.ReplaceAll(s, "#", "##") }

// windowName is a label that is safe to show. Labels hold titles written by
// agents, and tmux expands names in several places, so they get no "#" at all.
func windowName(label string) string { return strings.ReplaceAll(label, "#", "") }

// pane is how tmux finds the window's pane, and through it the window and the
// session.
func pane(w *core.Window) string {
	id, _, _ := strings.Cut(w.Block, "@")
	return id
}

func (t tmux) rename(ctx context.Context, w *core.Window, label string) error {
	_, err := t.run(ctx, w.Session, "rename-window", "-t", pane(w), windowName(label))
	return err
}

// show selects the window. In the same tmux server it also switches the
// person's client to it. Elsewhere it returns the command that attaches.
func (t tmux) show(ctx context.Context, w *core.Window) (attach *exec.Cmd, err error) {
	if _, err := t.run(ctx, w.Session, "select-window", "-t", pane(w)); err != nil {
		return nil, err
	}
	if socket, _, _ := strings.Cut(os.Getenv("TMUX"), ","); socket == w.Session {
		_, err := t.run(ctx, w.Session, "switch-client", "-t", pane(w))
		return nil, err
	}
	attach = exec.Command(string(t), "-S", w.Session, "attach-session", "-t", pane(w))
	attach.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { // tmux refuses to nest
		return strings.HasPrefix(v, "TMUX=") || strings.HasPrefix(v, "TMUX_PANE=")
	})
	return attach, nil
}

// capture returns the text on the window's screen.
func (t tmux) capture(ctx context.Context, w *core.Window) (string, error) {
	return t.run(ctx, w.Session, "capture-pane", "-p", "-J", "-t", pane(w))
}

// submit pastes text into the window's terminal and presses enter.
func (t tmux) submit(ctx context.Context, w *core.Window, text string) error {
	buffer := "agenda-" + w.Agent
	if _, err := t.run(ctx, w.Session, "set-buffer", "-b", buffer, "--", text); err != nil {
		return err
	}
	if _, err := t.run(ctx, w.Session, "paste-buffer", "-d", "-p", "-b", buffer, "-t", pane(w)); err != nil {
		return err
	}
	if err := pause(ctx); err != nil {
		return err
	}
	return t.press(ctx, w, "Enter")
}

func (t tmux) press(ctx context.Context, w *core.Window, key string) error {
	// While the person scrolls back, keys go to tmux and not to the agent.
	if _, err := t.run(ctx, w.Session, "copy-mode", "-q", "-t", pane(w)); err != nil {
		return err
	}
	if _, err := t.run(ctx, w.Session, "send-keys", "-t", pane(w), key); err != nil {
		return err
	}
	return pause(ctx)
}

func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(settle):
		return nil
	}
}

// panes returns the panes on a server whose program still runs. A server stops
// after its last window, so without one there are none.
func (t tmux) panes(ctx context.Context, socket string) (map[string]bool, error) {
	out, err := t.run(ctx, socket, "list-panes", "-a", "-F", paneFormat+" #{pane_dead}")
	if errors.Is(err, errNoServer) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for line := range strings.Lines(out) {
		if id, dead, _ := strings.Cut(strings.TrimSpace(line), " "); dead != "1" {
			live[id] = true
		}
	}
	return live, nil
}
