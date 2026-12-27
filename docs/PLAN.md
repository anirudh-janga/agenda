# The plan

This is agenda's own plan, written the way agenda expects plans to be written:
**plan → waves → stories → tasks**. Every story has a goal, acceptance criteria,
and post-success checks that try it in the real world rather than in a unit test.

## Goal

One binary, one TOML file and one SQLite database on your machine. Agents plan
and carry out work through MCP tools; you watch and steer from a terminal UI.
It is strictly for software projects: planning, implementation and operations,
over months.

## Shape

```
 agents (Claude Code, …)            you
        │ MCP over HTTP              │ keyboard
        ▼                            ▼
 ┌──────────────┐            ┌──────────────┐
 │ server       │            │ TUI          │
 │ MCP tools    │            └──────┬───────┘
 │ scheduler    │                   │
 └──────┬───────┘                   │
        └────────► core rules ◄─────┘
                       │
                 SQLite (WAL)          config.toml
```

`agenda` runs both in one process. `agenda serve` runs only the server. Whichever
agenda has the address serves; a UI that finds it taken waits to take over.

| Package | Job |
| --- | --- |
| `internal/config` | Load and validate the TOML file, resolve paths |
| `internal/core` | The rules and the database. The only package that writes SQL |
| `internal/mcpserver` | Turns MCP tool calls into core operations |
| `internal/scheduler` | Fires routines when they are due |
| `internal/logfile` | Keeps the server's log in a file; the TUI shows the problems in it |
| `internal/tui` | Reads core, draws it, sends the few human actions |

### Decisions

1. **Tools are intentions, not tables.** An agent calls `create_plan` with the
   whole tree, or `claim_story` and gets a full brief. It never inserts a row.
2. **Rules live in core.** Gates apply equally to MCP, the TUI and the scheduler.
3. **Waves are ordered.** Stories in one wave can be worked on in parallel. The
   next wave opens when every story in the current one is done or cancelled.
4. **Done has to be earned.** A story needs its tasks finished and every
   acceptance criterion passed with evidence. It then sits in `verifying` until
   its post-success checks also pass. A failed check sends it back to work.
5. **Drafts are inert.** Nothing can be claimed until a plan is activated, by an
   agent tool or by you in the TUI.
6. **Messages are per recipient and need an ack.** A broadcast becomes one row
   per agent, so every row shows sent, read or acked. An unacked message keeps
   coming back, so a crashed agent does not lose work. Messages are only between
   agents, whatever program each runs in. What needs you is state of the plan and
   shows there: drafts, blocked stories, lost agents and human checks.
7. **Routines are messages on a timer.** When one is due, agenda sends its
   prompt to an agent's inbox. The agent's normal loop picks it up. agenda does
   not start agent processes itself.
8. **Reserved names.** `agenda` is the system and `user` is you.
9. **Planner and worker are different.** A capable model writes the plan. Any
   model may carry it out, perhaps months later and with no memory of the
   planning. So a story must stand alone: `details` is required, `context` is
   shared by the whole plan, and claiming a story returns all of it at once,
   with the notes earlier workers left.
10. **Local by default.** The server binds to loopback. Any other address needs a
   token in the config.

### Status

- **Plan**: `draft → active ⇄ paused → done`, plus `archived`
- **Story**: `todo → in_progress → verifying → done`, plus `blocked`, `cancelled`
- **Check**: `pending → passed | failed`
- **Task**: `todo → doing → done`, plus `skipped`
- **Message**: `sent → read → acked`

## Wave 1: Foundation

### 1.1 Config and CLI
**Goal:** a binary that sets up its own config file and data directory.
- Accept: `agenda init` writes a commented TOML file and never overwrites one
- Accept: unknown keys and invalid values fail with a message naming the key
- Accept: a non-loopback address without a token is refused
- Accept: CI runs build, vet and race tests on every PR
- Post-success: run `init` on a clean home directory and load the result

### 1.2 Database and plans
**Goal:** store a whole plan atomically and read it back as a tree.
- Accept: versioned migrations run once and are safe with two processes
- Accept: a story without a goal, details, acceptance criterion or post-success check is rejected
- Accept: a failure part-way leaves nothing behind
- Accept: waves and stories can be added to a live plan
- Post-success: create a plan in one process and read it from another

### 1.3 Execution rules
**Goal:** agents can take work and finish it, but only honestly.
- Accept: two agents claiming at once never get the same story
- Accept: waves open in order; drafts and paused plans cannot be claimed
- Accept: completion is refused with a list of exactly what is missing
- Accept: a claim can be released, blocked, or taken over from a dead agent
- Accept: every change is recorded in an activity log
- Post-success: take a two-wave plan from draft to done

## Wave 2: Agents

### 2.1 Messages
**Goal:** agents, you and agenda can talk, and the sender can see it was read.
- Accept: direct, broadcast and reply messages
- Accept: unacked messages are redelivered; only the recipient can ack
- Accept: agenda announces blocked stories, newly opened waves and finished plans
- Accept: a message to `agenda` gets an automatic answer
- Post-success: two agents hold a conversation across a restart

### 2.2 MCP server
**Goal:** everything above is available to any MCP client over HTTP.
- Accept: high-level tools for planning, execution, messages and overview
- Accept: identity comes from `?agent=name` or a tool argument
- Accept: inbox checks can wait for a message, so loops are cheap
- Accept: rule violations come back as tool errors an agent can act on
- Accept: server instructions teach the protocol
- Post-success: a real MCP client over real HTTP completes a story

## Wave 3: Terminal UI

### 3.1 Plan tree
**Goal:** see any plan and open it down to a single task.
- Accept: plan → wave → story → task, expand and collapse, with progress
- Accept: plans are in four trees: Drafts, Open, Paused, and Closed for done and
  archived ones. Empty ones are hidden; Paused and Closed start folded
- Accept: zen mode, on at the start, shows only active plans; `z` turns it off and on
- Accept: `d` opens a dialog with goal, criteria, checks, evidence and activity
- Accept: every row, on all screens, shows its state separated by dots: next to the
  title when it is one word, under it when there is more
- Accept: live refresh keeps the selection and what is open
- Accept: readable on light and dark terminal backgrounds
- Accept: usable at 80×24, no broken layout on resize
- Post-success: watch an agent's changes appear without pressing a key

### 3.2 Stats and what needs you
**Goal:** see at a glance how things are going and where you are needed.
- Accept: Stats counts messages by acked or waiting; the conversation itself is
  for agents, through the tools
- Accept: what needs you is counted on Plans
- Accept: Stats lists agents with last-seen time and how many stories they hold
- Accept: activating, pausing and unblocking are left to agents, without keys in the UI
- Post-success: send and ack over MCP, see the counts change

## Wave 4: Routines

### 4.1 Scheduler
**Goal:** recurring work reaches the right agent on time.
- Accept: cron expressions with a time zone, validated when created
- Accept: after downtime a missed routine fires once, not once per missed slot
- Accept: no pile-up: a run is skipped while the previous one is unacked
- Accept: two schedulers never fire the same run twice
- Accept: tools to create, change, list, delete and run now
- Post-success: a routine fires on the clock and an agent acks it

### 4.2 Routines view
**Goal:** see what runs, when, and whether it was picked up.
- Accept: schedule, next run, recipient and run history
- Accept: pause, resume and run now from the TUI
- Post-success: run one from the TUI and see it reach the agent

## Wave 5: Ready for daily use

### 5.1 Plugin for any agent harness
**Goal:** installing one plugin gives an agent the MCP connection and the skills
to use it well, whichever harness it runs in.
- Accept: one skill per level: plan, wave, story and task, plus messages and routines
- Accept: skills use the open `SKILL.md` format and name no particular harness
- Accept: the MCP server is registered by the plugin
- Accept: a harness without plugin support can still use the same files, and any
  MCP client can get the skills as prompts
- Post-success: a real agent with only the plugin installed plans and finishes a story

### 5.2 Ship it
**Goal:** a new user goes from clone to a working agent loop with the README.
- Accept: README covers setup, connecting an agent, looping and running at login
- Accept: `agenda backup` makes a consistent copy while the server is running
- Accept: an end-to-end test drives the built binary
- Post-success: follow the README from scratch with a real agent client

### 5.3 Releases
**Goal:** agenda can be installed without Go.
- Accept: a version tag publishes archives for macOS and Linux, on Intel and ARM
- Accept: each release has checksums, and the binary reports the tag as its version
- Post-success: the README's download command installs a working agenda

## Wave 6: Agents in tmux windows

agenda uses [tmux](https://github.com/tmux/tmux) to start agents and to show how
they are doing.

### 6.1 Start agents
**Goal:** one command starts the agent of your choice on a plan, wave, story or task.
- Accept: agents come only from the config file; `agenda init` writes entries for Claude, Antigravity (`agy`), Codex and OpenCode
- Accept: a plan or wave starts one agent for each story that is ready
- Accept: an agent started on a task does only that task, then releases the story
- Accept: one window per story, in the tmux session that agenda runs in or, by choice and outside tmux, in one session per plan, without stealing the focus
- Accept: agents keep their own permission prompts; agenda never turns them off
- Accept: a failed start frees the story; a closed window is noticed and reported
- Accept: the window's name follows the story's state and tasks
- Accept: agents cannot start agents or choose where they run; only the person can
- Post-success: start two stories with different agents and see both finish

### 6.2 Windows in the UI
**Goal:** start agents and go to their windows without leaving agenda.
- Accept: `s` starts agents on the selected plan, wave, story or task
- Accept: choose one agent, or several that take turns
- Accept: the form is a small dialog that leaves the list in view, like every form
- Accept: in the form on a story or task, one key starts a certain agent; the keys can be changed
- Accept: `o` goes to a story's window, from inside tmux and from outside; the footer
  shows it only when the selected story has one
- Post-success: run a wave from the UI

### 6.3 Get past usage limits
**Goal:** an agent stopped by its provider's limit goes on as soon as it can,
with nobody watching.
- Accept: recognises the limit messages of Claude Code, Codex, Antigravity and OpenCode
- Accept: shows until when, on the story and the agent
- Accept: sends the agent on at the reset time, once, even with two agendas running
- Accept: leaves agents alone that wait and go on by themselves
- Accept: never types into an agent that is working
- Accept: repeated limits are not retried in a tight loop
- Post-success: an agent that hits a real limit overnight has gone on by morning

## Wave 7: Reviews

### 7.1 Revisions of a draft
**Goal:** several models improve one plan without making copies of it.
- Accept: revisions from different agents sit side by side in the plan, with their critiques
- Accept: a proposal never changes the draft or another revision
- Accept: finalizing adopts one revision or a merged plan, and is refused if there are unread ones
- Accept: a final plan takes no more revisions; edits change the final version
- Accept: a draft under review cannot be activated or edited
- Accept: an existing draft can become a revision of another
- Post-success: two models revise a real plan, a third merges them, and the result is carried out

### 7.2 Human checks for a wave
**Goal:** you see what a wave produced before the next one builds on it.
- Accept: a check has steps to set up, validate, confirm and tear down, shown as a tree
- Accept: only the person can pass or fail it
- Accept: you are asked when the last story of the wave is finished, and the next wave waits
- Accept: a failure reaches the agents of the wave, and you are asked again after the fix
- Accept: revisions carry human checks too
- Post-success: check a real wave using nothing but its steps

### 7.3 Attribution, repository and links
**Goal:** months later you can tell who did a story, with which model, and where the result is.
- Accept: a story lists every agent that worked on it, not only the last one
- Accept: program and model are kept as they were at the time, even when a name is reused
- Accept: tasks, checks, revisions and history name who was behind them
- Accept: a plan has a repository, and plans and stories have links
- Accept: addresses with passwords or tokens in them are refused
- Post-success: trace a merged pull request back to the agent and model that wrote it

## How each story ships

One branch, one small PR. Tests pass locally with the race detector, the story's
post-success check is run for real, the diff gets a high-level review for
blocking problems, those are fixed, and then it is merged.
