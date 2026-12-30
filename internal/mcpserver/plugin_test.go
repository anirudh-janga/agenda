package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const pluginDir = "../../plugin/"

func readJSON(t *testing.T, path string) (out object) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}

func TestPluginManifestsAgree(t *testing.T) {
	open, claude := readJSON(t, pluginDir+"plugin.json"), readJSON(t, pluginDir+".claude-plugin/plugin.json")
	for _, field := range []string{"name", "version", "description"} {
		if open[field] != claude[field] {
			t.Errorf("%s differs: %v and %v", field, open[field], claude[field])
		}
	}
}

// Skills that name tools which do not exist would send agents astray, and a
// tool that no skill mentions will not be used.
func TestSkillsMatchTheServer(t *testing.T) {
	c := connect(t, serve(t, "").URL+"/mcp?agent=x")
	tools, err := c.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(pluginDir + "skills/*/SKILL.md")
	if len(files) == 0 {
		t.Fatal("no skills")
	}
	mentioned := map[string]bool{}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(filepath.Dir(file))
		if !strings.HasPrefix(string(b), "---\nname: "+name+"\n") {
			t.Errorf("%s: the name must match the folder", file)
		}
		description, body, err := parseSkill(string(b))
		if err != nil || len(description) > 1024 {
			t.Errorf("%s: bad description: %v", file, err)
		}
		for _, m := range regexp.MustCompile("`([a-z]+(_[a-z]+)+)`").FindAllStringSubmatch(body, -1) {
			mentioned[m[1]] = true
		}
		p, err := c.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: name})
		if err != nil {
			t.Errorf("not offered as a prompt: %v", err)
		} else if p.Messages[0].Content.(*mcp.TextContent).Text != body {
			t.Errorf("prompt %s differs from the skill", name)
		}
	}
	notTools := map[string]bool{"wait_seconds": true, "story_id": true, "plan_id": true, "take_over": true, "reply_to": true, "next_run": true, "in_progress": true, "from_plan_id": true, "human_checks": true, "move_to_wave_id": true}
	for _, tool := range tools.Tools {
		if !mentioned[tool.Name] {
			t.Errorf("no skill mentions the tool %s", tool.Name)
		}
		notTools[tool.Name] = true
	}
	for word := range mentioned {
		if !notTools[word] {
			t.Errorf("a skill mentions %s, which is not a tool", word)
		}
	}
}
