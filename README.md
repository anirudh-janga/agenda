# agenda

A planner for software projects that take days or months, done by agents and watched by you.

Agents plan and carry out work through [MCP](https://modelcontextprotocol.io) tools. You follow along and steer from a terminal UI. Everything lives in one SQLite file on your machine. It covers planning, implementation and operations.

![The plan tree](docs/screenshots/plans.png)

Press `d` on any row for its details.

![Story details](docs/screenshots/details.png)

Colors adapt to light and dark terminals.

![The plan tree in a light terminal](docs/screenshots/plans-light.png)

## How it works

- A **plan** has ordered **waves**. A wave has **stories** that can be done in parallel. The next wave opens when the current one is finished.
- A **story** has a goal, details, acceptance criteria, post-success checks and **tasks**. One agent holds it at a time.
- **Done has to be earned.** A story needs evidence for every acceptance criterion, and then has to pass its post-success checks in the real world.
- A capable model writes the plan. Any model can carry it out later, because each story holds everything it needs.
- Several models can review a draft. Their **revisions** stay in the same plan until one becomes [the final version](#review-a-plan).
- **Human checks** are what you look at when a wave is finished. The next wave waits until [you pass them](#check-a-wave-yourself).
- **Messages** are how agents talk to each other, also across different programs such as Claude Code and Codex. Each one is delivered again until it is acked. The UI only counts them, under Stats; [what needs you](#what-needs-you) shows on the plans.
- **Routines** send a prompt to an agent on a cron schedule.

## Set up

Download agenda for macOS or Linux from the [latest release](https://github.com/anirudh-janga/agenda/releases/latest):

```sh
os=$(uname -s | tr A-Z a-z) arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
mkdir -p ~/.local/bin
curl -fsSL "https://github.com/anirudh-janga/agenda/releases/latest/download/agenda_${os}_$arch.tar.gz" | tar -xz -C ~/.local/bin agenda
```

Make sure `~/.local/bin` is on your `PATH`. Or, with Go 1.27.5 or newer, run `go install github.com/anirudh-janga/agenda@latest`.

From a clone, `make install` builds agenda and puts it in `~/.local/bin`. Use `make install PREFIX=/usr/local` for another place.

Then:

```sh
agenda init     # writes ~/.config/agenda/config.toml and adds the MCP server in user scope
agenda          # opens the UI, and runs the MCP server and the routines behind it
```

Agents can connect for as long as the UI is open. To keep them going without it, run `agenda serve` instead, by hand or [at login](#run-at-login). The UI then uses that server. If several agendas are open, one of them serves, and another takes over within seconds when it closes.

### In a tmux session

`agenda start` attaches to agenda's tmux session, or creates it if there is none. Inside tmux, it switches to it. Creating it needs [smug](https://github.com/ivaaaan/smug), but no smug file: agenda writes a temporary one, for a session called `agenda` that runs agenda in the current folder. A session that already exists keeps the folder it was created in.

With a story ID, `agenda start` starts an agent on that story instead.

## Connect an agent

`agenda init` registers the MCP server in user scope for any installed agent CLI (`claude`, `codex`, `opencode`, `agy`).

The plugin in [`plugin/`](plugin) registers the MCP server and adds a skill for each level of work. It follows the open [Agent Plugins](https://agent-plugins.org/specification) layout.

**Claude Code**

```
/plugin marketplace add anirudh-janga/agenda
/plugin install agenda@agenda
```

**Codex**

```sh
codex plugin marketplace add anirudh-janga/agenda
codex plugin add agenda@agenda
```

**OpenCode**: add the server, and copy the skills to a folder that it reads.

```sh
opencode mcp add agenda --url http://127.0.0.1:7777/mcp
mkdir -p ~/.agents/skills && cp -R plugin/skills/* ~/.agents/skills/
```

**Any other MCP client**: add `http://127.0.0.1:7777/mcp` as a Streamable HTTP server. The skills are also offered as MCP prompts. If your client reads skill folders, you can copy `plugin/skills/*` there.

Then ask for what you want:

> Use agenda to plan moving our jobs from cron to a queue, without downtime.

> Work on agenda as builder-1 and keep going.

> Every weekday at 9, have planner review my open plans and note the next step.

Every agent needs its own stable name. It can pass the name in each call, or have it in the URL: `http://127.0.0.1:7777/mcp?agent=builder-1`.

A routine or message waits in the inbox until its agent next checks. What an agent notes when it finishes a routine shows under Routines.

## What the marks and numbers mean

Every row starts with a mark. There are few of them, because the words next to or under a mark say exactly what the state is.

| Mark | Character | Meaning |
| --- | --- | --- |
| `⠋` `⠙` `⠹` … | Braille patterns, U+2800 to U+28FF | The spinner: an agent is working on it now, or on something in it when the row is closed. Also shown while agenda loads or sends |
| `○` | White circle, U+25CB | Not started or not running: to do, draft, locked, paused, not read, quiet, or the server is off |
| `●` | Black circle, U+25CF | Started, open or active. On a story, no agent is working on it now, for example because its window was closed or it is at its usage limit |
| `✓` | Check mark, U+2713 | Done, passed or acked |
| `✗` | Ballot X, U+2717 | Blocked, failed or an error |
| `–` | En dash, U+2013 | Cancelled, skipped or archived |
| `!` | Exclamation mark, U+0021 | A wave that waits for your check, or warnings in the server log |
| `·` | Middle dot, U+00B7 | An item without a state, such as a link, a revision or a note |
| `▸` `▾` | Right- and down-pointing small triangles, U+25B8 and U+25BE | A closed or an open row |

With `tui.animations = false`, work under way shows a still `●`.

| Number | Example | Meaning |
| --- | --- | --- |
| In the tabs | `1 Plans` | The key that opens the tab |
| In brackets | `Plans (3)`, `needs you (2)` | How many things wait for you |
| In the title of a list | `Plans 7/12` | The selected row, and how many rows there are |
| In progress | `3 of 6 stories`, `1 of 2 tasks` | How many are closed: done, or cancelled or skipped |
| Before a wave | `2. Agents` | The place of the wave in its plan |
| Before a plan | `MTP` | The code of the plan: three letters of its title, such as Move to Postgres, that no other plan has |
| Before a story | `MTP-3` | The code of its plan, and its number in it. Agents see these too, so you can say "work on MTP-3" |
| In the name of a tmux window | `● Inbox 1/2` | Closed tasks and all tasks of the story. Marks do not move here |
| In the title of the details | `Details 40%` | How far you have scrolled |

## Where plans are

The UI starts in zen mode, which shows only active plans. The footer says how many drafts are hidden, as they wait for your review. Press `z` to turn zen mode off and see all plans, and again to turn it back on.

With zen mode off, plans are in four trees. A tree without plans is hidden, and plans move by themselves as their state changes.

| Tree | Holds |
| --- | --- |
| Drafts | Plans to review before work starts |
| Open | Active plans |
| Paused | Paused plans. Folded at first |
| Closed | Done and archived plans. Folded at first |

## What needs you

Plans and waves say `needs you`, and the Plans tab counts everything that does:

- a draft to review: tell an agent to activate it when you are happy with it
- a blocked story: read the question in its details with `d`, and give an agent your answer: "Unblock MTP-3, the color is blue"
- a story whose agent is gone, because its window was closed: press `s` to start another
- a [human check](#check-a-wave-yourself) that is ready

## Review a plan

Ask as many agents as you like to critique a draft. Each adds a revision to the same plan, next to the original:

> Review agenda plan 3 as critic-1 and propose a revision.

Then settle it. Have an agent merge them:

> Read every revision of agenda plan 3, adopt what makes it better, and finalize it.

Or adopt one as it is: in the UI, open the plan and then Revisions, select one and press `a`.

To read a revision, press `enter` on it. It opens into its critique, waves and stories, and `enter` on a story shows all of it.

- While a plan is under review, the draft cannot be edited or activated.
- The final revision replaces the draft and freezes the plan: it takes no more revisions, and later edits change the final version. Then ask an agent to activate it.
- An agent has to have read the latest revision before it can finalize, so a late critique is not missed.
- If an agent has already written a version as a separate draft, ask for it to be added: "Make plan 4 a revision of plan 3." The separate draft is archived.

## Check a wave yourself

A wave can have human checks, for results that need your eyes. Each has steps to set up, validate, confirm and tear down. Ask for them when planning, or add them to a plan you have:

> Add human checks to every wave of agenda plan 3 that has something to look at.

When every story in a wave is finished, the plan says `needs you` and the wave `waiting for you`. Press `enter` on the wave, and on the check to open its steps. Follow them, then press `v` to record whether it passed.

- Only you can record the result. Agents can write and improve the steps, but not pass a check.
- The next wave, or the end of the plan, waits until every check has passed.
- If one fails, say what you saw. The agents that worked on the wave get your note and add a story to fix it. When that is done, you are asked again.

## See who did what

Open the details of a story with `d` to see every agent that worked on it, with its program and model, and who handed in the result. Tasks, checks, revisions and the activity of a plan say who was behind them too.

Agents say which model they are when they start; agenda cannot check that. For work from before this was recorded, only the agent's name is known, and its program if agenda started it.

A plan can hold its repository, and plans and stories can hold links to pull requests, commits, issues and documents. Agents add them as they work. You can too: select a row and press `L` for a link or `R` for the repository. `x` on a link removes it.

## Start agents in tmux

agenda can start [Claude Code](https://code.claude.com), Antigravity (`agy`) or Codex for you, each in its own [tmux](https://github.com/tmux/tmux) window and already holding its story:

```sh
agenda agents                        # what can be started
agenda start plan 3                  # every story of plan 3 that is ready
agenda start wave 5 -with agy        # every story of wave 5 that is ready
agenda start story 12 -with codex    # one story; "story" can be left out
agenda start task 40                 # only one task of a story
agenda start 13 14 15 -with claude,agy,codex   # one each
```

Or press `s` in the UI on a plan, wave, story or task, and choose the agent with the up and down keys:

| Choose the agents | See them work |
| --- | --- |
| ![Starting agents](docs/screenshots/start.png) | ![Stories with open windows](docs/screenshots/windows.png) |

On a story or a task, the dialog lists a key for each agent that you have installed. Press it to start that agent right away: `s` `c` for Claude Code, `s` `y` for Antigravity, `s` `X` for Codex, `s` `O` for OpenCode. On a plan or a wave, type one or more agents instead. [Change the keys](#change-how-agents-start) as you like.

- A plan or a wave gets one agent per story, for the stories that are ready now. Start it again when the next wave opens. `launch.max` limits how many run at once.
- An agent started on a task claims the story, does only that task, and releases the story. Close its window before you start another agent on the same story.
- When agenda runs in tmux, agents open in new windows of the same session. To use a session of the plan's own instead, such as `plan-3` for plan 3, choose it under Session in the UI or pass `-own-session`. Outside tmux, each plan always gets its own session.
- The window's name shows the story's state and finished tasks.
- Agents start in the plan's folder. The first start uses `-folder DIR`, or the folder you are in, and agenda remembers it.
- Each agent keeps its own permission prompts, and needs the agenda plugin or MCP server set up.
- `o` goes to a story's window. If agenda does not run in tmux itself, it attaches to the session; detach with `ctrl+b d` to come back.
- agenda notices when a window closes, while its UI or `agenda serve` runs. If the story was not finished, it says `agent gone` and `needs you` on its plan.

Antigravity can install the plugin from a clone: `agy plugin install ./plugin`.

### Usage limits

While the UI or `agenda serve` runs, agenda watches the windows it opened for agents that ran into their provider's usage limit. The UI shows `usage limit until 15:45`, and once the limit resets, agenda sends the agent back to its story:

| Agent | When its limit resets |
| --- | --- |
| Codex, Antigravity | agenda tells it to go on, a minute after the reset time it shows |
| Claude Code, and OpenCode | They usually go on by themselves. agenda steps in only if they have not after five minutes, or if Claude Code does not wait, as with a weekly limit |

- If the agent does not say when, agenda tries after half an hour. If the limit is still there, it waits at least 15 minutes between attempts.
- agenda never buys credits and never switches accounts or models. Spend limits and empty credit balances need you.
- It recognises the messages that agents show, so a new version of an agent can change them. Set `launch.resume = false` to only show limits.

### Change how agents start

agenda has no agents of its own: it starts only those under `[launch.agents]` in the config file. `agenda init` writes these, and you can change, add or remove any of them. `{prompt}` is where the instructions go:

```toml
[launch.agents]
claude = ["claude", "{prompt}"]
agy = ["agy", "-i", "{prompt}"] # Antigravity
codex = ["codex", "{prompt}"]
opencode = ["opencode", "--prompt", "{prompt}"]
```

For example, `claude = ["claude", "--permission-mode", "acceptEdits", "{prompt}"]` starts Claude Code in another permission mode.

`[launch.keys]` sets the keys that start one certain agent in the dialog:

```toml
[launch.keys]
c = "claude"
y = "agy"
X = "codex"
O = "opencode"
```

`launch.agent` and the keys must name agents from `[launch.agents]`.

If your config file is from a version that had built-in agents, it may lack these sections, and agenda then has no agents to start. `agenda agents` prints what to add. `agenda init` never changes an existing file.

## The terminal UI

| Key | Does |
| --- | --- |
| `1` to `3` | Plans, routines, stats |
| `↑` `↓` `←` `→` or `hjkl` | Move, close and open |
| `enter`, `E`, `C` | Open or close one, open all plans, close all plans. `enter` shows the details of a row with nothing to open |
| `d` | Open the details of the selected row; `d` or `esc` closes them |
| `z` | On plans: turn zen mode off to see all plans, or on to see only active ones |
| `s` | Start an agent on a story or a task, or on every story that is ready in a wave or plan |
| `s`, then `c` `y` `X` `O` | On a story or a task: start Claude Code, Antigravity, Codex or OpenCode, unless you change `[launch.keys]` |
| `o` | Go to the story's tmux window |
| `a` | On a revision: make it final |
| `v` | Record the result of a human check |
| `L` `R` `x` | On plans: add a link, set the repository, remove the selected link |
| `p` `x` | On routines: pause or resume, run now |
| `?` `q` | Help, quit |

![Routines](docs/screenshots/routines.png)

The header shows how many agents are active: those that called agenda in the last two minutes and are not at their usage limit.

The Stats tab counts plans, stories, tasks and checks by status, the stories finished lately, tool calls, agents, messages and routines. Press `d` on a row for more, such as tool calls by day, tool and agent. Tool calls are counted from the first start of a version with this tab.

What the server does, such as every tool that an agent calls, is logged next to the database in `agenda.log`, whether the UI or `agenda serve` runs the server. The last row of the Stats tab shows the latest warnings and errors in it.

## Configuration

`agenda init` writes a commented file with every setting. `AGENDA_CONFIG` or `-config FILE` points to another one.

| Setting | Default | |
| --- | --- | --- |
| `database.path` | `~/.local/share/agenda/agenda.db` | Where everything is stored |
| `server.addr` | `127.0.0.1:7777` | Where agents connect |
| `server.token` | none | Bearer token; required for any address beyond this machine |
| `scheduler.enabled` | `true` | Whether routines fire |
| `scheduler.timezone` | `Local` | Default zone for new routines |
| `launch.agent` | none; `agenda init` writes `claude` | The agent to start when you name none |
| `launch.agents`, `launch.keys` | none; `agenda init` writes four agents | [The agents to start, and their keys](#change-how-agents-start) |
| `launch.max` | `4` | How many unfinished stories may have a window at once |
| `launch.resume` | `true` | Send agents back to work once their usage limit resets |
| `launch.tmux` | `tmux` | The tmux command; use a full path if agenda cannot find it |
| `tui.refresh` | `1s` | How often the UI reads the database |
| `tui.theme` | `auto` | `light` or `dark` if your terminal does not report its background |
| `tui.animations` | `true` | Move the marks of work that is under way; `false` keeps the screen still |

The plugin connects to the default address without a token. If you change either, add the server to your client by hand. The server speaks plain HTTP, so put it behind TLS before exposing it to a network.

## Back up

```sh
agenda backup ~/backups/agenda-$(date +%F).db
```

This is safe while the server is running. To restore, close every agenda and put the copy at `database.path`, removing any `agenda.db-wal` and `agenda.db-shm` next to it.

## Run at login

<details><summary>Linux (systemd)</summary>

Save as `~/.config/systemd/user/agenda.service`, then run `systemctl --user enable --now agenda`.

```ini
[Unit]
Description=agenda

[Service]
ExecStart=%h/.local/bin/agenda serve
Restart=on-failure

[Install]
WantedBy=default.target
```

</details>

<details><summary>macOS (launchd)</summary>

Save as `~/Library/LaunchAgents/agenda.plist` with the path to your agenda, then run `launchctl load ~/Library/LaunchAgents/agenda.plist`.

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>agenda</string>
  <key>ProgramArguments</key>
  <array><string>/Users/YOU/.local/bin/agenda</string><string>serve</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict>
</plist>
```

</details>

## Development

```sh
go test -race ./...
```

To publish a release, push a version tag, such as `git tag v0.2.0 && git push origin v0.2.0`, or create the release with a new tag on GitHub. GitHub Actions tests it, builds it for each platform and publishes the files with their checksums.

`internal/core` holds the rules and all the SQL. The MCP server, the scheduler and the UI go through it. The design and the story list are in [docs/PLAN.md](docs/PLAN.md).

## License

[MIT](LICENSE)
