package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/charmbracelet/x/term"
)

// sessionName is agenda's tmux session, and the smug file that describes it.
const sessionName = "agenda"

// openSession attaches to agenda's tmux session, or has smug create it. The
// command takes over this process, so that tmux gets the terminal directly.
func openSession() error {
	inTmux := os.Getenv("TMUX") != ""
	if !inTmux && !(term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())) {
		return errors.New("opening the tmux session needs a terminal")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("opening the session needs tmux: %w", err)
	}
	exists := exec.Command(tmux, "has-session", "-t", "="+sessionName).Run() == nil
	command := sessionCommand(exists, inTmux)
	path, err := exec.LookPath(command[0])
	if err != nil {
		return fmt.Errorf("opening the session needs %s: %w", command[0], err)
	}
	return fmt.Errorf("%s: %w", path, syscall.Exec(path, command, os.Environ())) // returns only if it fails
}

// sessionCommand returns the command that opens the session. smug must not
// open one that exists: when it cannot attach, it kills the session.
func sessionCommand(exists, inTmux bool) []string {
	switch {
	case !exists:
		return []string{"smug", "start", sessionName, "--attach"}
	case inTmux:
		return []string{"tmux", "switch-client", "-t", "=" + sessionName}
	default:
		return []string{"tmux", "attach-session", "-t", "=" + sessionName}
	}
}
