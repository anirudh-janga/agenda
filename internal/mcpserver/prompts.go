package mcpserver

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// addPrompts offers every NAME/SKILL.md in skills as a prompt called NAME.
func addPrompts(s *mcp.Server, skills fs.FS) error {
	files, err := fs.Glob(skills, "*/SKILL.md")
	if err != nil {
		return err
	}
	for _, file := range files {
		b, err := fs.ReadFile(skills, file)
		if err != nil {
			return err
		}
		name := path.Dir(file)
		description, body, err := parseSkill(string(b))
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		s.AddPrompt(&mcp.Prompt{Name: name, Description: description},
			func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				return &mcp.GetPromptResult{Description: description, Messages: []*mcp.PromptMessage{
					{Role: "user", Content: &mcp.TextContent{Text: body}}}}, nil
			})
	}
	return nil
}

// parseSkill splits a skill into its description and its instructions.
func parseSkill(text string) (description, body string, err error) {
	header, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !ok {
		return "", "", fmt.Errorf("no front matter")
	}
	for _, line := range strings.Split(header, "\n") {
		if d, ok := strings.CutPrefix(line, "description: "); ok {
			return d, strings.TrimSpace(body), nil
		}
	}
	return "", "", fmt.Errorf("no description")
}
