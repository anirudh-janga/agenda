package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/anirudh-janga/agenda/internal/config"
)

const mcpServerName = "agenda"

type mcpClient struct {
	name       string
	command    string
	addArgs    func(url, token string) []string
	removeArgs func() []string // run before retrying addArgs when the server already exists
	tokenNote  string          // printed when server.token is set
}

var mcpClients = []mcpClient{
	{
		name:    "antigravity",
		command: "agy",
		addArgs: func(url, token string) []string {
			args := []string{"mcp", "add", "--type", "http"}
			if token != "" {
				args = append(args, "--header", "Authorization: Bearer "+token)
			}
			return append(args, mcpServerName, url)
		},
	},
	{
		name:    "claude",
		command: "claude",
		addArgs: func(url, token string) []string {
			args := []string{"mcp", "add", "--scope", "user", "--transport", "http", mcpServerName, url}
			if token != "" {
				args = append(args, "--header", "Authorization: Bearer "+token)
			}
			return args
		},
		removeArgs: func() []string {
			return []string{"mcp", "remove", "--scope", "user", mcpServerName}
		},
	},
	{
		name:    "codex",
		command: "codex",
		addArgs: func(url, _ string) []string {
			return []string{"mcp", "add", mcpServerName, "--url", url}
		},
		tokenNote: "set bearer_token_env_var in ~/.codex/config.toml for server.token",
	},
	{
		name:    "opencode",
		command: "opencode",
		addArgs: func(url, token string) []string {
			args := []string{"mcp", "add", mcpServerName, "--global", "--url", url}
			if token != "" {
				args = append(args, "--header", "Authorization=Bearer "+token)
			}
			return args
		},
	},
}

func initConfig(ctx context.Context, path string, out io.Writer) error {
	created, err := config.Init(path)
	if err != nil {
		return err
	}
	if created {
		fmt.Fprintln(out, "Wrote", path)
	} else {
		fmt.Fprintln(out, "Kept the existing", path)
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://%s/mcp", c.Server.Addr)
	fmt.Fprintln(out, "Database:", c.Database.Path)
	fmt.Fprintln(out, "Server:  ", url)
	return registerMCP(ctx, url, c.Server.Token, out)
}

func registerMCP(ctx context.Context, url, token string, out io.Writer) error {
	var errs []error
	for _, client := range mcpClients {
		bin, err := exec.LookPath(client.command)
		if err != nil {
			continue
		}
		if err := client.register(ctx, bin, url, token); err != nil {
			errs = append(errs, err)
			continue
		}
		if token != "" && client.tokenNote != "" {
			fmt.Fprintf(out, "Added MCP server to %s (%s)\n", client.name, client.tokenNote)
		} else {
			fmt.Fprintf(out, "Added MCP server to %s\n", client.name)
		}
	}
	return errors.Join(errs...)
}

func (c mcpClient) register(ctx context.Context, bin, url, token string) error {
	args := c.addArgs(url, token)
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil && c.removeArgs != nil && strings.Contains(strings.ToLower(string(out)), "already exists") {
		if rmOut, rmErr := exec.CommandContext(ctx, bin, c.removeArgs()...).CombinedOutput(); rmErr != nil {
			return fmt.Errorf("could not update %s MCP server: %w\n%s", c.name, rmErr, bytes.TrimSpace(rmOut))
		}
		out, err = exec.CommandContext(ctx, bin, args...).CombinedOutput()
	}
	if err != nil {
		msg := bytes.TrimSpace(out)
		if len(msg) > 0 {
			return fmt.Errorf("could not add MCP server to %s: %w\n%s", c.name, err, msg)
		}
		return fmt.Errorf("could not add MCP server to %s: %w", c.name, err)
	}
	return nil
}
