package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// smugProject is the smug file that describes agenda's tmux session.
const smugProject = "agenda"

// openSession attaches to agenda's tmux session, or creates it if there is
// none. smug decides which, as only it knows the session's name. It takes over
// this process, so that tmux gets the terminal and its signals directly.
func openSession() error {
	smug, err := exec.LookPath("smug")
	if err != nil {
		return fmt.Errorf("opening agenda's tmux session needs smug (https://github.com/ivaaaan/smug): %w", err)
	}
	// Inside tmux, smug only switches to the session with --attach.
	if err := syscall.Exec(smug, []string{"smug", "start", smugProject, "--attach"}, os.Environ()); err != nil {
		return fmt.Errorf("%s: %w", smug, err)
	}
	return nil // not reached: smug has replaced agenda
}
