package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
)

// sessionName is agenda's tmux session.
const sessionName = "agenda"

// openSession attaches to agenda's tmux session. If there is none, smug first
// creates it in the current folder. tmux takes over this process, so that it
// gets the terminal directly.
func openSession(configPath string) error {
	inTmux := os.Getenv("TMUX") != ""
	if !inTmux && !(term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())) {
		return errors.New("opening the tmux session needs a terminal")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("opening the session needs tmux: %w", err)
	}
	if exec.Command(tmux, "has-session", "-t", "="+sessionName).Run() != nil {
		if err := createSession(configPath); err != nil {
			return err
		}
	}
	command := []string{"tmux", "attach-session", "-t", "=" + sessionName}
	if inTmux {
		command[1] = "switch-client"
	}
	return fmt.Errorf("%s: %w", tmux, syscall.Exec(tmux, command, os.Environ())) // returns only if it fails
}

// createSession has smug create the session from a temporary file. The session
// runs this same program and config, whatever the PATH and environment in tmux.
func createSession(configPath string) error {
	smug, err := exec.LookPath("smug")
	if err != nil {
		return fmt.Errorf("creating the session needs smug: %w", err)
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if configPath, err = filepath.Abs(configPath); err != nil {
		return err
	}
	content, err := smugFile(root, program, "-config", configPath)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "agenda-smug-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, sessionName+".yml")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return err
	}
	// Detached, smug is done with the file when it returns.
	if out, err := exec.Command(smug, "start", "--file", path, "--detach").CombinedOutput(); err != nil {
		return fmt.Errorf("smug could not create the session: %w\n%s", err, bytes.TrimSpace(out))
	}
	return nil
}

// smugFile describes a session with one window, which runs command in root.
func smugFile(root string, command ...string) ([]byte, error) {
	type window struct {
		Name     string   `json:"name"`
		Commands []string `json:"commands"`
	}
	quoted := make([]string, len(command))
	for i, arg := range command {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	content, err := json.Marshal(struct { // JSON is also YAML
		Session string   `json:"session"`
		Root    string   `json:"root"`
		Windows []window `json:"windows"`
	}{sessionName, root, []window{{sessionName, []string{strings.Join(quoted, " ")}}}})
	if err != nil {
		return nil, err
	}
	// smug expands variables in the text of the file, before it parses it.
	return bytes.ReplaceAll(content, []byte("$"), []byte(`\u0024`)), nil
}
