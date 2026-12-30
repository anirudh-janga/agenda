package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anirudh-janga/agenda/internal/core"
)

func serve(t *testing.T, token string) *httptest.Server {
	t.Helper()
	store, err := core.Open(t.Context(), filepath.Join(t.TempDir(), "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(Options{Store: store, Token: token, Version: "test", Timezone: "Asia/Tokyo",
		Skills: os.DirFS("../../plugin/skills"), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); store.Close() })
	return srv
}

type client struct {
	t *testing.T
	*mcp.ClientSession
}

func connect(t *testing.T, url string) client {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return client{t, session}
}

type object = map[string]any

// call runs a tool and returns its decoded answer, or the text of a tool error.
func (c client) call(tool string, args object) (object, string) {
	c.t.Helper()
	res, err := c.CallTool(c.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		c.t.Fatalf("%s: %v", tool, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	var out object
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		c.t.Fatalf("%s answered %q: %v", tool, text, err)
	}
	return out, ""
}

func (c client) ok(tool string, args object) object {
	c.t.Helper()
	out, failure := c.call(tool, args)
	if failure != "" {
		c.t.Fatalf("%s: %s", tool, failure)
	}
	return out
}

func (c client) refused(tool string, args object, want string) {
	c.t.Helper()
	if _, failure := c.call(tool, args); !strings.Contains(failure, want) {
		c.t.Errorf("%s was refused with %q, want %q", tool, failure, want)
	}
}

func ids(list any) (out []any) {
	for _, item := range list.([]any) {
		out = append(out, item.(object)["id"])
	}
	return out
}

func TestStoryOverHTTP(t *testing.T) {
	srv := serve(t, "")
	planner := connect(t, srv.URL+"/mcp?agent=planner")
	worker := connect(t, srv.URL+"/mcp") // names itself in each call

	if out := worker.ok("claim_story", object{"agent": "worker"}); out["story"] != nil || out["reason"] != "no plan is active" {
		t.Errorf("unexpected answer with no work: %v", out)
	}
	plan := planner.ok("create_plan", object{
		"title": "Move to Postgres", "goal": "One database to run", "kind": "migration", "context": "no downtime", "activate": true,
		"waves": []object{{"title": "Start", "stories": []object{{
			"title": "Copy the tables", "goal": "Every row is in Postgres", "details": "Run scripts/copy.sh against staging first",
			"acceptance_criteria": []string{"Row counts match"}, "post_success_checks": []string{"Staging runs on it for a day"},
			"tasks": []object{{"title": "Copy"}},
		}}}},
	})
	if plan["progress"] != "0 of 1 stories finished" {
		t.Errorf("unexpected plan %v", plan)
	}

	in := worker.ok("check_inbox", object{"agent": "worker"})["messages"]
	worker.ok("ack_messages", object{"agent": "worker", "message_ids": ids(in)})

	brief := worker.ok("claim_story", object{"agent": "worker"})
	st := brief["story"].(object)
	if brief["plan_context"] != "no downtime" || st["details"] != "Run scripts/copy.sh against staging first" {
		t.Errorf("the brief is not self-contained: %v", brief)
	}
	outline := worker.ok("get_plan", object{"agent": "worker", "plan_id": plan["id"]})["waves"].([]any)[0].(object)["stories"].([]any)[0].(object)
	if code, _ := st["code"].(string); plan["code"] == "" || code != fmt.Sprint(plan["code"], "-1") || outline["code"] != code {
		t.Errorf("the story has the code %v, and %v in the outline of its plan", st["code"], outline["code"])
	}
	id := st["id"]
	worker.refused("complete_story", object{"agent": "worker", "story_id": id, "summary": "x"}, "acceptance criterion")
	worker.refused("claim_story", object{"agent": "other", "story_id": id}, "in_progress by worker")

	worker.ok("add_note", object{"agent": "worker", "story_id": id, "text": "dense"})
	worker.ok("update_tasks", object{"agent": "worker", "story_id": id, "updates": []object{{"id": ids(st["tasks"])[0], "status": "done"}}})
	pass := func(list any) object {
		return object{"agent": "worker", "story_id": id, "results": []object{{"id": ids(list)[0], "passed": true, "evidence": "notes.md"}}}
	}
	worker.ok("record_checks", pass(st["acceptance_criteria"]))
	if out := worker.ok("complete_story", object{"agent": "worker", "story_id": id, "summary": "read it"}); out["status"] != "verifying" {
		t.Errorf("unexpected status %v", out)
	}
	if out := worker.ok("record_checks", pass(st["post_success_checks"])); out["status"] != "done" || out["plan_status"] != "done" {
		t.Errorf("unexpected status %v", out)
	}
}

func TestReviewOverHTTP(t *testing.T) {
	srv := serve(t, "")
	ann, bob := connect(t, srv.URL+"/mcp?agent=ann"), connect(t, srv.URL+"/mcp?agent=bob")
	ann.ok("create_plan", object{"title": "Queue", "goal": "g", "waves": []object{{"title": "One", "stories": []object{{
		"title": "First", "goal": "g", "details": "d", "acceptance_criteria": []string{"a"}, "post_success_checks": []string{"p"}}}}}})
	plan := bob.ok("get_revision", object{"plan_id": 1, "number": 1})["plan"].(object)
	plan["title"] = "Better queue" // what is read can be sent back
	out := bob.ok("propose_revision", object{"plan_id": 1, "summary": "The title was vague", "plan": plan})
	if out["review"] != "under review, latest revision 2" || len(out["revisions"].([]any)) != 2 || out["title"] != "Queue" {
		t.Errorf("unexpected answer %v", out)
	}
	ann.refused("set_plan_status", object{"plan_id": 1, "status": "active"}, "under review")
	ann.refused("finalize_plan", object{"plan_id": 1, "latest_revision": 1, "adopt_revision": 1}, "get_revision")
	if out := ann.ok("finalize_plan", object{"plan_id": 1, "latest_revision": 2, "adopt_revision": 2}); out["review"] != "final since revision 3" || out["title"] != "Better queue" {
		t.Errorf("unexpected answer %v", out)
	}
	bob.refused("propose_revision", object{"plan_id": 1, "summary": "One more"}, "is final")
}

func TestHumanChecksOverHTTP(t *testing.T) {
	ann := connect(t, serve(t, "").URL+"/mcp?agent=ann")
	ann.ok("create_plan", object{"title": "Globe", "goal": "g", "activate": true, "waves": []object{{"title": "One", "stories": []object{{
		"title": "First", "goal": "g", "details": "d", "acceptance_criteria": []string{"a"}, "post_success_checks": []string{"p"}}},
		"human_checks": []object{{"title": "It spins", "steps": []string{"look"}, "confirm": []string{"it turns"}}}}}})
	ann.refused("add_human_checks", object{"wave_id": 1, "checks": []object{{"title": "x", "steps": []string{"look"}, "confirm": []string{}}}}, "confirm needs")
	ann.ok("add_human_checks", object{"wave_id": 1, "checks": []object{{"title": "It glows", "steps": []string{"look"}, "confirm": []string{"light"}}}})
	out := ann.ok("edit_human_check", object{"human_check_id": 1, "setup": []string{"npm run dev"}, "teardown": []string{"stop it"}})
	checks := out["waves"].([]any)[0].(object)["human_checks"].([]any)
	first := checks[0].(object)
	if len(checks) != 2 || first["title"] != "It spins" || first["status"] != "pending" || first["setup"].([]any)[0] != "npm run dev" {
		t.Errorf("unexpected checks %v", checks)
	}
}

func TestLinksAndAttributionOverHTTP(t *testing.T) {
	ann := connect(t, serve(t, "").URL+"/mcp?agent=ann")
	ann.ok("create_plan", object{"title": "Globe", "goal": "g", "activate": true, "repository": object{"url": "https://github.com/o/r", "branch": "main"},
		"waves": []object{{"title": "One", "stories": []object{{
			"title": "First", "goal": "g", "details": "d", "acceptance_criteria": []string{"a"}, "post_success_checks": []string{"p"}}}}}})
	brief := ann.ok("claim_story", object{})
	if brief["repository"].(object)["branch"] != "main" || !strings.Contains(fmt.Sprint(brief), "introduce_self") {
		t.Errorf("unexpected brief %v", brief)
	}
	ann.ok("introduce_self", object{"program": "claude", "model": "opus"})
	if brief = ann.ok("claim_story", object{}); strings.Contains(fmt.Sprint(brief), "introduce_self") {
		t.Errorf("still asked to introduce itself: %v", brief)
	}
	ann.refused("add_link", object{"story_id": 1, "url": "https://me:secret@example.com/x"}, "passwords")
	link := ann.ok("add_link", object{"story_id": 1, "url": "https://github.com/o/r/pull/7"})
	if link["kind"] != "pull_request" || link["added_by"] != "ann" {
		t.Errorf("unexpected link %v", link)
	}
	plan := ann.ok("get_plan", object{"plan_id": 1})
	st := plan["waves"].([]any)[0].(object)["stories"].([]any)[0].(object)
	by := st["worked_by"].([]any)[0].(object)
	if by["agent"] != "ann" || by["program"] != "claude" || by["model"] != "opus" || len(st["links"].([]any)) != 1 {
		t.Errorf("unexpected story %v", st)
	}
	ann.ok("remove_link", object{"link_id": link["id"]})
	ann.refused("remove_link", object{"link_id": link["id"]}, "")
	ann.refused("set_repository", object{"plan_id": 1, "url": ""}, "url is required")
	ann.ok("set_repository", object{"plan_id": 1, "url": "git@github.com:o/other.git"})
}

func TestMessagesOverHTTP(t *testing.T) {
	srv := serve(t, "")
	ann, bob := connect(t, srv.URL+"/mcp?agent=ann"), connect(t, srv.URL+"/mcp?agent=bob")
	if out := ann.ok("send_message", object{"to": "bbo", "subject": "s", "body": "b"}); out["warning"] == nil {
		t.Error("no warning about an unknown recipient")
	}
	go ann.CallTool(context.Background(), &mcp.CallToolParams{Name: "send_message", Arguments: object{"to": "bob", "subject": "hi", "body": "b"}})
	list := bob.ok("check_inbox", object{"wait_seconds": 20})["messages"]
	if len(ids(list)) != 1 {
		t.Fatalf("unexpected inbox %v", list)
	}
	bob.ok("ack_messages", object{"message_ids": ids(list), "note": "seen"})
	last := ann.ok("list_messages", object{"limit": 1})["messages"].([]any)[0].(object)
	if last["ack_note"] != "seen" {
		t.Errorf("the sender cannot see the ack: %v", last)
	}
}

func TestIdentityIsRequired(t *testing.T) {
	srv := serve(t, "")
	connect(t, srv.URL+"/mcp").refused("list_plans", nil, "say who you are")
	connect(t, srv.URL+"/mcp?agent=user").refused("list_plans", nil, "reserved")
}

func TestHTTPGuards(t *testing.T) {
	srv := serve(t, "secret")
	status := func(path string, header ...string) int {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader("{}"))
		if path == "/healthz" {
			req.Method = "GET"
		}
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if got := status("/healthz"); got != 200 {
		t.Errorf("healthz: %d", got)
	}
	if got := status("/mcp"); got != 401 {
		t.Errorf("no token: %d", got)
	}
	if got := status("/mcp", "Authorization", "Bearer secret"); got == 401 || got == 403 {
		t.Errorf("right token: %d", got)
	}
	if got := status("/mcp", "Authorization", "Bearer secret", "Origin", "https://evil.example"); got != 403 {
		t.Errorf("cross-origin: %d", got)
	}
}

func TestRoutinesOverHTTP(t *testing.T) {
	c := connect(t, serve(t, "").URL+"/mcp?agent=ann")
	c.refused("create_routine", object{"name": "n", "schedule": "whenever", "to": "bob", "prompt": "p"}, "schedule")
	r := c.ok("create_routine", object{"name": "standup", "schedule": "0 9 * * *", "to": "bob", "prompt": "Report"})
	if next, _ := r["next_run"].(string); r["timezone"] != "Asia/Tokyo" || !strings.Contains(next, "T09:00:00+09:00") {
		t.Errorf("unexpected routine %v", r)
	}
	id := object{"routine_id": r["id"]}
	c.ok("run_routine", id)
	in := c.ok("check_inbox", object{"agent": "bob"})["messages"].([]any)
	if len(in) != 1 || in[0].(object)["subject"] != "Routine: standup" {
		t.Errorf("unexpected inbox %v", in)
	}
	if r := c.ok("edit_routine", object{"routine_id": r["id"], "paused": true}); r["paused"] != true || r["next_run"] != nil {
		t.Errorf("not paused: %v", r)
	}
	c.ok("delete_routine", id)
	c.refused("run_routine", id, "no routine")
}

func TestWaveEditingAndMovingOverHTTP(t *testing.T) {
	ann := connect(t, serve(t, "").URL+"/mcp?agent=ann")
	s := func(title string) object {
		return object{"title": title, "goal": "g", "details": "d", "acceptance_criteria": []string{"a"}, "post_success_checks": []string{"p"}}
	}
	plan := ann.ok("create_plan", object{
		"title": "Merge", "goal": "g", "activate": true,
		"waves": []object{
			{"title": "One", "stories": []object{s("a")}},
			{"title": "Two", "stories": []object{s("b")}},
			{"title": "Three", "stories": []object{s("c")}},
		},
	})
	waves := plan["waves"].([]any)
	w1, w2, w3 := waves[0].(object)["id"], waves[1].(object)["id"], waves[2].(object)["id"]
	storyC := waves[2].(object)["stories"].([]any)[0].(object)["id"]

	out := ann.ok("edit_wave", object{"wave_id": w1, "title": "All work", "goal": "Combined"})
	if got := out["waves"].([]any)[0].(object); got["title"] != "All work" || got["goal"] != "Combined" {
		t.Errorf("unexpected edited wave: %v", got)
	}

	out = ann.ok("move_stories", object{"story_ids": []any{storyC}, "wave_id": w1})
	if len(out["waves"].([]any)[0].(object)["stories"].([]any)) != 2 {
		t.Fatalf("story was not moved: %v", out["waves"])
	}

	ann.ok("delete_wave", object{"wave_id": w3})
	ann.refused("delete_wave", object{"wave_id": w2}, "not empty")
	out = ann.ok("delete_wave", object{"wave_id": w2, "move_to_wave_id": w1})
	finalWaves := out["waves"].([]any)
	if len(finalWaves) != 1 || len(finalWaves[0].(object)["stories"].([]any)) != 3 {
		t.Errorf("unexpected waves after merge: %v", finalWaves)
	}
	ann.refused("delete_wave", object{"wave_id": w1}, "only wave")
}
