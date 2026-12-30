package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anirudh-janga/agenda/internal/core"
)

// maxWait stays under the 60 second limit many clients put on a tool call.
const maxWait = 50 * time.Second

// caller is embedded in every tool's input.
type caller struct {
	Agent string `json:"agent,omitempty" jsonschema:"your stable agent name; needed unless the server URL has ?agent=NAME"`
}

func (c caller) name() string { return c.Agent }

// add registers a tool. It resolves who is calling, records that they are
// around and what they called, and reports errors as tool errors the agent can read and act on.
func add[In interface{ name() string }](s *mcp.Server, store *core.Store, log *slog.Logger, readOnly bool,
	name, description string, do func(ctx context.Context, agent string, in In) (any, error)) {
	no := false
	tool := &mcp.Tool{Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &no, OpenWorldHint: &no}}
	mcp.AddTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		agent := in.name()
		if agent == "" && req.Extra != nil {
			agent = req.Extra.Header.Get(agentHeader)
		}
		if agent == "" {
			return nil, nil, errors.New("say who you are: pass agent with a stable name such as \"builder-1\"")
		}
		if err := store.Seen(ctx, agent); err != nil {
			return nil, nil, err
		}
		out, err := do(ctx, agent, in)
		// A caller that hung up still made the call, but nothing refused it.
		refused := err != nil && ctx.Err() == nil
		if err := store.CountCall(context.WithoutCancel(ctx), agent, name, refused); err != nil {
			log.Warn("could not count the call", "tool", name, "agent", agent, "error", err)
		}
		if err != nil {
			log.Warn("tool refused", "tool", name, "agent", agent, "error", err)
			return nil, nil, err
		}
		log.Debug("tool called", "tool", name, "agent", agent)
		return nil, out, nil
	})
}

func addTools(s *mcp.Server, o Options) {
	addPlanTools(s, o.Store, o.Log)
	addWorkTools(s, o.Store, o.Log)
	addMessageTools(s, o.Store, o.Log)
	addRoutineTools(s, o.Store, o.Log, o.Timezone)
}

// outline is a plan without the long texts, to save the reader's context.
type outline struct {
	ID         int64           `json:"id"`
	Code       string          `json:"code"`
	Title      string          `json:"title"`
	Goal       string          `json:"goal"`
	Context    string          `json:"context,omitempty"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Repository core.Repository `json:"repository,omitzero"`
	Links      []*core.Link    `json:"links,omitempty"`
	Progress   string          `json:"progress"`
	// Review is empty for a plan that was never revised.
	Review    string           `json:"review,omitempty"`
	Revisions []*core.Revision `json:"revisions,omitempty"`
	Waves     []waveOutline    `json:"waves,omitempty"`
}

type waveOutline struct {
	ID          int64              `json:"id"`
	Title       string             `json:"title"`
	Goal        string             `json:"goal,omitempty"`
	State       string             `json:"state"`
	Stories     []storyOutline     `json:"stories"`
	HumanChecks []*core.HumanCheck `json:"human_checks,omitempty"`
}

type storyOutline struct {
	ID       int64               `json:"id"`
	Code     string              `json:"code"`
	Title    string              `json:"title"`
	Goal     string              `json:"goal"`
	Status   string              `json:"status"`
	Assignee string              `json:"assignee,omitempty"`
	Summary  string              `json:"summary,omitempty"`
	WorkedBy []*core.Contributor `json:"worked_by,omitempty"`
	Links    []*core.Link        `json:"links,omitempty"`
}

func summarize(p *core.Plan) outline {
	closed, total := p.Progress()
	o := outline{ID: p.ID, Code: p.Code, Title: p.Title, Goal: p.Goal, Kind: p.Kind, Status: p.Status, Repository: p.Repository,
		Progress: fmt.Sprintf("%d of %d stories finished", closed, total)}
	if final := p.Final(); final != nil {
		o.Review = fmt.Sprintf("final since revision %d", final.Number)
	} else if p.UnderReview() {
		o.Review = fmt.Sprintf("under review, latest revision %d", len(p.Revisions))
	}
	return o
}

func outlinePlan(p *core.Plan) outline {
	o := summarize(p)
	o.Context, o.Revisions, o.Links = p.Context, p.Revisions, p.Links
	for _, w := range p.Waves {
		wo := waveOutline{ID: w.ID, Title: w.Title, Goal: w.Goal, State: p.State(w), Stories: []storyOutline{}, HumanChecks: w.HumanChecks}
		for _, st := range w.Stories {
			wo.Stories = append(wo.Stories, storyOutline{st.ID, st.Code, st.Title, st.Goal, st.Status, st.Assignee, st.Summary, st.Contributors, st.Links})
		}
		o.Waves = append(o.Waves, wo)
	}
	return o
}

func outlined(p *core.Plan, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return outlinePlan(p), nil
}

// reviewed answers a change to a review. The agent knows the plan already.
func reviewed(p *core.Plan, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	o := summarize(p)
	o.Revisions = p.Revisions
	return o, nil
}

type proposeIn struct {
	caller
	PlanID int64 `json:"plan_id"`
	core.NewRevision
}

type revisionIn struct {
	caller
	PlanID int64 `json:"plan_id"`
	Number int   `json:"number" jsonschema:"1 is the original plan"`
}

type finalizeIn struct {
	caller
	PlanID int64 `json:"plan_id"`
	core.FinalRevision
}

type createPlanIn struct {
	caller
	core.NewPlan
}

type addWavesIn struct {
	caller
	PlanID int64          `json:"plan_id"`
	Waves  []core.NewWave `json:"waves"`
}

type editWaveIn struct {
	caller
	WaveID int64 `json:"wave_id"`
	core.WaveEdit
}

type moveStoriesIn struct {
	caller
	StoryIDs []int64 `json:"story_ids" jsonschema:"IDs of the stories to move"`
	WaveID   int64   `json:"wave_id" jsonschema:"destination wave ID in the same plan"`
}

type deleteWaveIn struct {
	caller
	WaveID       int64 `json:"wave_id"`
	MoveToWaveID int64 `json:"move_to_wave_id,omitempty" jsonschema:"wave ID in the same plan to merge stories and human checks into before deleting; omit only if the wave is already empty"`
}

type addStoriesIn struct {
	caller
	WaveID  int64           `json:"wave_id"`
	Stories []core.NewStory `json:"stories"`
}

type addHumanChecksIn struct {
	caller
	WaveID int64                `json:"wave_id"`
	Checks []core.NewHumanCheck `json:"checks"`
}

type editHumanCheckIn struct {
	caller
	CheckID int64 `json:"human_check_id"`
	core.HumanCheckEdit
}

type repositoryIn struct {
	caller
	PlanID int64 `json:"plan_id"`
	core.Repository
}

type addLinkIn struct {
	caller
	core.NewLink
}

type removeLinkIn struct {
	caller
	LinkID int64 `json:"link_id"`
}

type introduceIn struct {
	caller
	Program string `json:"program" jsonschema:"the program you run in, such as claude, codex or agy"`
	Model   string `json:"model" jsonschema:"the exact name of the model you are, or 'unknown' if you were not told; do not guess"`
}

type editStoryIn struct {
	caller
	StoryID int64 `json:"story_id"`
	core.StoryEdit
}

type planStatusIn struct {
	caller
	PlanID int64  `json:"plan_id"`
	Status string `json:"status" jsonschema:"active, paused or archived"`
}

type listPlansIn struct {
	caller
	Statuses []string `json:"statuses,omitempty" jsonschema:"any of draft, active, paused, done, archived; defaults to all but archived"`
}

type planIn struct {
	caller
	PlanID int64 `json:"plan_id"`
}

type storyIn struct {
	caller
	StoryID int64 `json:"story_id"`
}

func addPlanTools(s *mcp.Server, store *core.Store, log *slog.Logger) {
	add(s, store, log, false, "create_plan",
		"Create a whole plan at once: ordered waves of stories, each with a goal, details, acceptance criteria, post-success checks and tasks. Any model may carry out a story later with no memory of this conversation, so put everything it needs in the story's details and the plan's context. To critique or improve an existing draft, use propose_revision instead of creating another plan.",
		func(ctx context.Context, agent string, in createPlanIn) (any, error) {
			return outlined(store.CreatePlan(ctx, agent, in.NewPlan))
		})
	add(s, store, log, false, "propose_revision",
		"Critique a draft plan, usually with an improved version of the whole plan. It is kept next to the other revisions of the same plan, so several agents can do this at once. The draft itself does not change until one revision is made final.",
		func(ctx context.Context, agent string, in proposeIn) (any, error) {
			return reviewed(store.ProposeRevision(ctx, agent, in.PlanID, in.NewRevision))
		})
	add(s, store, log, true, "get_revision",
		"Show one revision of a plan in full, every story included, as it was when it was proposed. Number 1 is the original. get_plan lists the revisions.",
		func(ctx context.Context, _ string, in revisionIn) (any, error) {
			return store.Revision(ctx, in.PlanID, in.Number)
		})
	add(s, store, log, false, "finalize_plan",
		"Settle the review of a draft, only when the person asked you to: adopt one revision as it is, or give a merged plan. It replaces the draft and freezes the plan: no more revisions, only edits to the final version. Story IDs change. The plan still has to be activated.",
		func(ctx context.Context, agent string, in finalizeIn) (any, error) {
			return outlined(store.FinalizePlan(ctx, agent, in.PlanID, in.FinalRevision))
		})
	add(s, store, log, false, "add_waves",
		"Append waves to an existing plan. A finished plan becomes active again.",
		func(ctx context.Context, agent string, in addWavesIn) (any, error) {
			return outlined(store.AddWaves(ctx, agent, in.PlanID, in.Waves))
		})
	add(s, store, log, false, "edit_wave",
		"Change a wave's title or goal.",
		func(ctx context.Context, agent string, in editWaveIn) (any, error) {
			return outlined(store.EditWave(ctx, agent, in.WaveID, in.WaveEdit))
		})
	add(s, store, log, false, "move_stories",
		"Move one or more stories to another wave in the same plan. Story IDs and codes do not change.",
		func(ctx context.Context, agent string, in moveStoriesIn) (any, error) {
			return outlined(store.MoveStories(ctx, agent, in.StoryIDs, in.WaveID))
		})
	add(s, store, log, false, "delete_wave",
		"Delete a wave from a plan and renumber the remaining waves. Pass move_to_wave_id to merge its stories and human checks into another wave first; without it, the wave must be empty. The last wave of a plan cannot be deleted.",
		func(ctx context.Context, agent string, in deleteWaveIn) (any, error) {
			return outlined(store.DeleteWave(ctx, agent, in.WaveID, in.MoveToWaveID))
		})
	add(s, store, log, false, "add_stories",
		"Append stories to an existing wave. A finished plan becomes active again.",
		func(ctx context.Context, agent string, in addStoriesIn) (any, error) {
			return outlined(store.AddStories(ctx, agent, in.WaveID, in.Stories))
		})
	add(s, store, log, false, "add_human_checks",
		"Add checks to a wave that only the person can pass, by looking at the result: how to set it up, what to do, what to confirm and how to clean up. The person is asked when every story in the wave is finished, and the next wave waits for them.",
		func(ctx context.Context, agent string, in addHumanChecksIn) (any, error) {
			return outlined(store.AddHumanChecks(ctx, agent, in.WaveID, in.Checks))
		})
	add(s, store, log, false, "edit_human_check",
		"Improve the instructions of a human check that has not passed, for example with the exact commands and URLs once they are known. Only the person can record the result.",
		func(ctx context.Context, agent string, in editHumanCheckIn) (any, error) {
			return outlined(store.EditHumanCheck(ctx, agent, in.CheckID, in.HumanCheckEdit))
		})
	add(s, store, log, false, "set_repository",
		"Record where a plan's code lives, and the branch that work starts from.",
		func(ctx context.Context, agent string, in repositoryIn) (any, error) {
			if strings.TrimSpace(in.URL) == "" {
				return nil, errors.New("url is required")
			}
			return outlined(store.SetRepository(ctx, agent, in.PlanID, in.Repository))
		})
	add(s, store, log, false, "add_link",
		"Attach a link to a story or plan: the pull request, commits, issues, documents. Also works on finished stories. Adding the same address again updates its title.",
		func(ctx context.Context, agent string, in addLinkIn) (any, error) {
			return store.AddLink(ctx, agent, in.NewLink)
		})
	add(s, store, log, false, "remove_link", "Remove a link that is wrong. The history keeps it.",
		func(ctx context.Context, agent string, in removeLinkIn) (any, error) {
			return ok(store.RemoveLink(ctx, agent, in.LinkID))
		})
	add(s, store, log, false, "introduce_self",
		"Say which program and model you are, so that your work is attributed to them. Call it once when you start, and again if your model changes.",
		func(ctx context.Context, agent string, in introduceIn) (any, error) {
			return ok(store.Introduce(ctx, agent, in.Program, in.Model))
		})
	add(s, store, log, false, "edit_story",
		"Refine an unfinished story: change its title, goal or details, or add checks and tasks. Existing checks cannot be removed.",
		func(ctx context.Context, agent string, in editStoryIn) (any, error) {
			return store.EditStory(ctx, agent, in.StoryID, in.StoryEdit)
		})
	add(s, store, log, false, "set_plan_status",
		"Activate a draft so its stories can be claimed, or pause or archive a plan.",
		func(ctx context.Context, agent string, in planStatusIn) (any, error) {
			return outlined(store.SetPlanStatus(ctx, agent, in.PlanID, in.Status))
		})
	add(s, store, log, true, "list_plans", "List plans with their status and progress.",
		func(ctx context.Context, _ string, in listPlansIn) (any, error) {
			plans, err := store.Plans(ctx, in.Statuses...)
			list := []outline{}
			for _, p := range plans {
				list = append(list, summarize(p))
			}
			return map[string]any{"plans": list}, err
		})
	add(s, store, log, true, "get_plan",
		"Show a plan's waves and stories with their status, links and who worked on them. Use get_story for a story's full details.",
		func(ctx context.Context, _ string, in planIn) (any, error) {
			return outlined(store.Plan(ctx, in.PlanID))
		})
	add(s, store, log, true, "get_story",
		"Show everything about a story, including its tasks, checks, evidence, notes and history, without claiming it.",
		func(ctx context.Context, _ string, in storyIn) (any, error) {
			return store.Brief(ctx, in.StoryID)
		})
}

type claimIn struct {
	caller
	StoryID  int64 `json:"story_id,omitempty" jsonschema:"a particular story; leave out to get the next one available"`
	PlanID   int64 `json:"plan_id,omitempty" jsonschema:"limit the choice to one plan"`
	TakeOver bool  `json:"take_over,omitempty" jsonschema:"with story_id: take it from another agent, only when that agent is gone"`
}

type updateTasksIn struct {
	caller
	StoryID int64             `json:"story_id"`
	Updates []core.TaskUpdate `json:"updates,omitempty"`
	Add     []core.NewTask    `json:"add,omitempty" jsonschema:"new tasks found along the way"`
}

type recordChecksIn struct {
	caller
	StoryID int64              `json:"story_id"`
	Results []core.CheckResult `json:"results"`
}

type completeIn struct {
	caller
	StoryID int64  `json:"story_id"`
	Summary string `json:"summary" jsonschema:"what was done and where the result is, for someone who was not there"`
}

type reasonIn struct {
	caller
	StoryID int64  `json:"story_id"`
	Reason  string `json:"reason"`
}

type noteIn struct {
	caller
	StoryID int64  `json:"story_id,omitempty" jsonschema:"the story the note belongs to"`
	PlanID  int64  `json:"plan_id,omitempty" jsonschema:"for a note about the plan as a whole"`
	Text    string `json:"text"`
}

func addWorkTools(s *mcp.Server, store *core.Store, log *slog.Logger) {
	add(s, store, log, false, "claim_story",
		"Take the next available story, or a particular one, and get a full brief. If you already hold a story in progress you get that one back. Also resumes a blocked story once the obstacle is gone.",
		func(ctx context.Context, agent string, in claimIn) (any, error) {
			if in.StoryID != 0 {
				return store.ClaimStory(ctx, agent, in.StoryID, in.TakeOver)
			}
			if in.TakeOver {
				return nil, errors.New("take_over needs a story_id")
			}
			b, err := store.ClaimNext(ctx, agent, in.PlanID)
			var none *core.NoWorkError
			if errors.As(err, &none) {
				return map[string]any{"story": nil, "reason": none.Reason,
					"next_step": "Call check_inbox with wait_seconds, then try again."}, nil
			}
			return b, err
		})
	add(s, store, log, false, "update_tasks",
		"Change the status or note of tasks on a story you hold, and add tasks you discover.",
		func(ctx context.Context, agent string, in updateTasksIn) (any, error) {
			return progress(store.UpdateTasks(ctx, agent, in.StoryID, in.Updates, in.Add))
		})
	add(s, store, log, false, "record_checks",
		"Record whether acceptance criteria or post-success checks passed, with evidence of what you observed. Only claim what you actually tested. Post-success checks come after complete_story; the story is done when the last one passes, and reopens if one fails.",
		func(ctx context.Context, agent string, in recordChecksIn) (any, error) {
			return progress(store.RecordChecks(ctx, agent, in.StoryID, in.Results))
		})
	add(s, store, log, false, "complete_story",
		"Say the work is finished. Refused with a list of what is missing unless every task is done or skipped and every acceptance criterion passed. Then test it in the real world and record the post-success checks.",
		func(ctx context.Context, agent string, in completeIn) (any, error) {
			return progress(store.CompleteStory(ctx, agent, in.StoryID, in.Summary))
		})
	add(s, store, log, false, "block_story",
		"Say you cannot go on and what you need. The person sees it on the story and the planner gets a message. You are free to claim another story.",
		func(ctx context.Context, agent string, in reasonIn) (any, error) {
			return progress(store.BlockStory(ctx, agent, in.StoryID, in.Reason))
		})
	add(s, store, log, false, "release_story",
		"Give a story back for any agent to claim. Anyone may release a blocked story once the obstacle is gone.",
		func(ctx context.Context, agent string, in reasonIn) (any, error) {
			return progress(store.ReleaseStory(ctx, agent, in.StoryID, in.Reason))
		})
	add(s, store, log, false, "cancel_story", "Drop a story that is no longer worth doing.",
		func(ctx context.Context, agent string, in reasonIn) (any, error) {
			return progress(store.CancelStory(ctx, agent, in.StoryID, in.Reason))
		})
	add(s, store, log, false, "add_note",
		"Record progress, a decision or a lesson on a story or plan. Every later worker on the plan sees recent notes.",
		func(ctx context.Context, agent string, in noteIn) (any, error) {
			return ok(store.AddNote(ctx, agent, in.PlanID, in.StoryID, in.Text))
		})
}

// progress answers a change to a story with where it stands now. The agent
// already has the brief, so the long texts are left out.
func progress(b *core.Brief, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	type check struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	checks := func(list []*core.Check) []check {
		out := []check{}
		for _, c := range list {
			out = append(out, check{c.ID, c.Status})
		}
		return out
	}
	return map[string]any{
		"story_id": b.Story.ID, "status": b.Story.Status, "plan_status": b.PlanStatus,
		"tasks":               b.Story.Tasks,
		"acceptance_criteria": checks(b.Story.Acceptance), "post_success_checks": checks(b.Story.PostSuccess),
		"next_step": b.NextStep,
	}, nil
}

func ok(err error) (any, error) {
	return map[string]any{"ok": err == nil}, err
}

type sendIn struct {
	caller
	core.NewMessage
}

type inboxIn struct {
	caller
	WaitSeconds int `json:"wait_seconds,omitempty" jsonschema:"when nothing is waiting, wait up to this long for a message; at most 50"`
}

type ackIn struct {
	caller
	MessageIDs []int64 `json:"message_ids"`
	Note       string  `json:"note,omitempty" jsonschema:"what you did about it; the sender can see this"`
}

type listMessagesIn struct {
	caller
	Everyone bool `json:"everyone,omitempty" jsonschema:"true for messages between others too"`
	Limit    int  `json:"limit,omitempty" jsonschema:"defaults to 20, at most 100"`
}

type listAgentsIn struct{ caller }

func addMessageTools(s *mcp.Server, store *core.Store, log *slog.Logger) {
	add(s, store, log, false, "send_message",
		"Send a message to another agent, to agenda or to 'all' agents, or reply to one. They get it the next time they check their inbox. The person does not get messages: use block_story when you need them.",
		func(ctx context.Context, agent string, in sendIn) (any, error) {
			sent, err := store.Send(ctx, agent, in.NewMessage)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"sent": sent}
			if to := sent[0].Recipient; len(sent) == 1 && to != core.System {
				agents, err := store.Agents(ctx)
				if err != nil {
					return nil, err
				}
				known := []string{}
				for _, a := range agents {
					known = append(known, a.Name)
					if a.Name == to {
						return out, nil
					}
				}
				out["warning"] = fmt.Sprintf("%s has never connected, so check the name. Known agents: %s", to, strings.Join(known, ", "))
			}
			return out, nil
		})
	add(s, store, log, false, "check_inbox",
		"Get your messages. Each one is delivered again on every call until you ack it, so act on it first and then ack.",
		func(ctx context.Context, agent string, in inboxIn) (any, error) {
			wait := min(max(time.Duration(in.WaitSeconds)*time.Second, 0), maxWait)
			list, err := store.Inbox(ctx, agent, wait)
			return map[string]any{"messages": list}, err
		})
	add(s, store, log, false, "ack_messages", "Confirm that you have read and dealt with messages. The sender can see it.",
		func(ctx context.Context, agent string, in ackIn) (any, error) {
			return ok(store.Ack(ctx, agent, in.MessageIDs, in.Note))
		})
	add(s, store, log, true, "list_messages",
		"Show the latest messages you sent or received, newest first, and whether they were read and acked.",
		func(ctx context.Context, agent string, in listMessagesIn) (any, error) {
			if in.Everyone {
				agent = ""
			}
			if in.Limit <= 0 {
				in.Limit = 20
			}
			list, err := store.Messages(ctx, agent, min(in.Limit, 100))
			return map[string]any{"messages": list}, err
		})
	add(s, store, log, true, "list_agents", "Show which agents exist, when they were last seen and what they are working on.",
		func(ctx context.Context, _ string, _ listAgentsIn) (any, error) {
			list, err := store.Agents(ctx)
			return map[string]any{"agents": list}, err
		})
}

type createRoutineIn struct {
	caller
	core.NewRoutine
}

type editRoutineIn struct {
	caller
	RoutineID int64 `json:"routine_id"`
	core.RoutineEdit
}

type routineIn struct {
	caller
	RoutineID int64 `json:"routine_id"`
}

type listRoutinesIn struct{ caller }

func addRoutineTools(s *mcp.Server, store *core.Store, log *slog.Logger, timezone string) {
	add(s, store, log, false, "create_routine",
		"Schedule recurring work. Each time it is due, its prompt arrives in the inbox of the agent it is for. A run is skipped while the previous one is not acked, and after downtime a missed routine runs once.",
		func(ctx context.Context, agent string, in createRoutineIn) (any, error) {
			if in.Timezone == "" {
				in.Timezone = timezone
			}
			return store.CreateRoutine(ctx, agent, in.NewRoutine)
		})
	add(s, store, log, false, "edit_routine", "Change a routine, or pause and resume it.",
		func(ctx context.Context, _ string, in editRoutineIn) (any, error) {
			return store.EditRoutine(ctx, in.RoutineID, in.RoutineEdit)
		})
	add(s, store, log, false, "delete_routine", "Delete a routine and its run history. To stop it for a while, pause it with edit_routine instead.",
		func(ctx context.Context, _ string, in routineIn) (any, error) {
			return ok(store.DeleteRoutine(ctx, in.RoutineID))
		})
	add(s, store, log, true, "list_routines", "List routines with their next run and what came of the latest ones.",
		func(ctx context.Context, _ string, _ listRoutinesIn) (any, error) {
			list, err := store.Routines(ctx)
			return map[string]any{"routines": list}, err
		})
	add(s, store, log, false, "run_routine", "Run a routine now, in addition to its schedule.",
		func(ctx context.Context, _ string, in routineIn) (any, error) {
			return store.RunRoutine(ctx, in.RoutineID)
		})
}
