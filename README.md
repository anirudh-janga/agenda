# agenda

A planner for work that takes days or months, done by agents and watched by you.

Agents plan and carry out work through [MCP](https://modelcontextprotocol.io) tools. You follow along and steer from a terminal UI. Everything lives in one SQLite file on your machine. Use it for software projects, learning, reading, or anything else with a goal.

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
- **Messages** connect agents, agenda and you. Each one is delivered again until it is acked, so you can see what was read.
- **Routines** send a prompt to an agent, or a reminder to you, on a cron schedule.

## Set up

You need Go 1.27.5 or newer.

```sh
go install github.com/anirudh-janga/agenda@latest
agenda init     # writes ~/.config/agenda/config.toml
agenda serve    # the MCP server and the routines; leave it running
```

In another terminal, `agenda` opens the UI.

## Connect an agent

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

**Any other MCP client**: add `http://127.0.0.1:7777/mcp` as a Streamable HTTP server. The skills are also offered as MCP prompts. If your client reads skill folders, you can copy `plugin/skills/*` there.

Then ask for what you want:

> Use agenda to plan reading *Designing Data-Intensive Applications*, 30 minutes on weekday evenings.

> Work on agenda as builder-1 and keep going.

> Every weekday at 9, have planner review my open plans and message me the next step.

Every agent needs its own stable name. It can pass the name in each call, or have it in the URL: `http://127.0.0.1:7777/mcp?agent=builder-1`.

agenda does not start agents. A routine or message waits in the inbox until its agent next checks.

## The terminal UI

| Key | Does |
| --- | --- |
| `1` to `4` | Plans, messages, routines, agents |
| `↑` `↓` `←` `→` or `hjkl` | Move, close and open |
| `enter`, `E`, `C` | Open or close one, open all, close all |
| `d` | Open the details of the selected row; `d` or `esc` closes them |
| `f` | Show open, done, archived or all plans |
| `a` `p` `u` | On plans: activate, pause, unblock a story |
| `c` `r` `a` | On messages: compose, reply, ack |
| `p` `x` | On routines: pause or resume, run now |
| `?` `q` | Help, quit |

| Messages | Routines |
| --- | --- |
| ![Messages](docs/screenshots/messages.png) | ![Routines](docs/screenshots/routines.png) |

## Configuration

`agenda init` writes a commented file with every setting. `AGENDA_CONFIG` or `-config FILE` points to another one.

| Setting | Default | |
| --- | --- | --- |
| `database.path` | `~/.local/share/agenda/agenda.db` | Where everything is stored |
| `server.addr` | `127.0.0.1:7777` | Where agents connect |
| `server.token` | none | Bearer token; required for any address beyond this machine |
| `scheduler.enabled` | `true` | Whether routines fire |
| `scheduler.timezone` | `Local` | Default zone for new routines |
| `tui.refresh` | `1s` | How often the UI reads the database |
| `tui.theme` | `auto` | `light` or `dark` if your terminal does not report its background |

The plugin connects to the default address without a token. If you change either, add the server to your client by hand. The server speaks plain HTTP, so put it behind TLS before exposing it to a network.

## Back up

```sh
agenda backup ~/backups/agenda-$(date +%F).db
```

This is safe while the server is running. To restore, stop the server and put the copy at `database.path`, removing any `agenda.db-wal` and `agenda.db-shm` next to it.

## Run at login

<details><summary>Linux (systemd)</summary>

Save as `~/.config/systemd/user/agenda.service`, then run `systemctl --user enable --now agenda`.

```ini
[Unit]
Description=agenda

[Service]
ExecStart=%h/go/bin/agenda serve
Restart=on-failure

[Install]
WantedBy=default.target
```

</details>

<details><summary>macOS (launchd)</summary>

Save as `~/Library/LaunchAgents/agenda.plist` with your own user name in the path, then run `launchctl load ~/Library/LaunchAgents/agenda.plist`.

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>agenda</string>
  <key>ProgramArguments</key>
  <array><string>/Users/YOU/go/bin/agenda</string><string>serve</string></array>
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

`internal/core` holds the rules and all the SQL. The MCP server, the scheduler and the UI go through it. The design and the story list are in [docs/PLAN.md](docs/PLAN.md).

## License

[MIT](LICENSE)
