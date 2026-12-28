package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/anirudh-janga/agenda/internal/core"
)

// rex is the path of the Rex CLI. A window is recorded as
//
//	Session  the Rex session's ID
//	Tab      the window's ID
//	Block    the block's ID
type rex string

// errNotFound means that a session, window or block no longer exists.
var errNotFound = errors.New("not found in Rex")

// InRex reports whether agenda runs in a Rex terminal.
func InRex() bool { return os.Getenv("REX_BLOCK") != "" }

// run calls the CLI. Its exit status 3 means that a target was not found.
func (r rex) run(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, string(r), args...)
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	what := strings.TrimSpace(stderr.String())
	if what == "" {
		what = err.Error()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return nil, fmt.Errorf("%w: %s", errNotFound, what)
	}
	return nil, fmt.Errorf("rex %s: %s", args[0], what)
}

// newSession creates a session whose first window runs command, and fills in
// where w ended up.
func (r rex) newSession(ctx context.Context, label string, w *core.Window, folder string, command []string) error {
	out, err := r.run(ctx, append([]string{"new", "--json", "--cwd=" + folder, "--window=" + w.Label, label, "--"}, command...)...)
	if err != nil {
		return err
	}
	var created struct {
		Session string `json:"session_id"`
	}
	if err := json.Unmarshal(out, &created); err != nil || created.Session == "" {
		return fmt.Errorf("rex new: unexpected answer %q", out)
	}
	w.Terminal = core.TerminalRex
	w.Session = created.Session
	w.Tab, err = r.only(ctx, "window", w.Session)
	if err == nil {
		w.Block, err = r.only(ctx, "block", w.Session)
	}
	if err != nil {
		// Do not leave an agent running that agenda has lost sight of.
		_, _ = r.run(ctx, "kill", w.Session)
	}
	return err
}

// only returns the ID of the one window or block in a new session.
func (r rex) only(ctx context.Context, kind, session string) (string, error) {
	out, err := r.run(ctx, kind, "ls", "--session="+session, "--quiet", "--short=false")
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return "", errors.New("the agent stopped as soon as it was started")
	}
	return ids[0], nil
}

// addWindow runs command in a new window of an existing session, without
// taking the focus from what the person is doing.
func (r rex) addWindow(ctx context.Context, session string, w *core.Window, folder string, command []string) error {
	out, err := r.run(ctx, append([]string{"run", "--json", "--focus=false", "--session=" + session, "--cwd=" + folder,
		"--label=" + w.Agent, "--"}, command...)...)
	if err != nil {
		return err
	}
	var created struct {
		Window string   `json:"window_id"`
		Blocks []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &created); err != nil || created.Window == "" || len(created.Blocks) == 0 {
		return fmt.Errorf("rex run: unexpected answer %q", out)
	}
	w.Terminal = core.TerminalRex
	w.Session, w.Tab, w.Block = session, created.Window, created.Blocks[0]
	// The window is open and running. A missing label is not worth failing for.
	_ = r.rename(ctx, w, w.Label)
	return nil
}

func (r rex) rename(ctx context.Context, w *core.Window, label string) error {
	_, err := r.run(ctx, "window", "rename", "--session="+w.Session, w.Tab, label)
	return err
}

// show selects the window in its session, and asks the app to go there. The
// app only does so when its Remote Control setting is on.
func (r rex) show(ctx context.Context, w *core.Window) (*exec.Cmd, error) {
	if _, err := r.run(ctx, "window", "focus", "--session="+w.Session, w.Tab); err != nil {
		return nil, err
	}
	if _, err := r.run(ctx, "do", "session.select", "session_id="+w.Session, "window_id="+w.Tab); err != nil {
		return nil, fmt.Errorf("the window is selected in its session, but the Rex app did not switch to it; turn on Remote Control in its settings (%w)", err)
	}
	return nil, nil
}

// capture returns the text of the window's terminal.
func (r rex) capture(ctx context.Context, w *core.Window) (string, error) {
	out, err := r.run(ctx, "capture", "--session="+w.Session, "--block="+w.Block, "--trim", "--unwrap")
	return string(out), err
}

// submit pastes text into the window's terminal and presses enter.
func (r rex) submit(ctx context.Context, w *core.Window, text string) error {
	_, err := r.run(ctx, "send", "--submit", "--session="+w.Session, "--block="+w.Block, text)
	return err
}

func (r rex) press(ctx context.Context, w *core.Window, key string) error {
	_, err := r.run(ctx, "send-key", "--session="+w.Session, "--block="+w.Block, key)
	return err
}

// blocks returns the IDs of every block on the server. A server that is not
// running is an error, unless startServer allows Rex to start it, which also
// restores its saved sessions.
func (r rex) blocks(ctx context.Context, startServer bool) (map[string]bool, error) {
	out, err := r.run(ctx, "block", "ls", "--all", "--quiet", "--short=false", fmt.Sprintf("--autostart=%t", startServer))
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, id := range strings.Fields(string(out)) {
		live[id] = true
	}
	return live, nil
}
