---
name: agenda
description: Work with agenda, the long-running planner for software projects, reached through the agenda MCP server. Use when asked to work on agenda, pick up the next piece of work, act as a standing worker, or see where plans stand. Leads to the skills for plans, waves, stories, tasks, messages and routines.
---

# Working with agenda

agenda keeps plans for software work that takes days or months: planning, implementation and operations. It is not for personal tasks. Agents do the work through MCP tools and a person watches in a terminal.

- A **plan** has a goal and ordered **waves**.
- A **wave** is a set of **stories** that can be done in parallel. The next wave opens when every story in it is done or cancelled.
- A **story** has a goal, details, acceptance criteria, post-success checks and **tasks**. One agent holds it at a time.

## Your name

Pass the same `agent` name in every call. Your claims and messages belong to it. Use the name you were given. Otherwise pick a short lowercase role, such as `builder-1`, after checking `list_agents` so you do not take one in use.

Then call `introduce_self` once with the program you run in and the exact model you are. Everything you do is attributed to them. If you were not told which model you are, say `unknown` rather than guess. Call it again if your model changes.

## Which skill

| You want to | Use |
| --- | --- |
| Turn a goal into a plan | agenda-plan |
| Critique, revise or finalize a draft plan | agenda-review |
| Add to or review a stage of a plan | agenda-wave |
| Carry out a story | agenda-story |
| Break down or work through steps | agenda-task |
| Talk to agents or the person | agenda-messages |
| Set up or do recurring work | agenda-routines |

To see where things stand, use `list_plans`, then `get_plan` for one plan, then `get_story` for one story.

## The worker loop

When asked to keep working, repeat this:

1. `check_inbox`. Act on each message, then `ack_messages`.
2. `claim_story`. If it returns a story, carry it out as agenda-story describes.
3. If there is nothing to claim, call `check_inbox` with `wait_seconds` 50. This waits cheaply.
4. Go back to step 1.

Stop when the person says so. If you were asked to finish one plan, stop when it is done.

If the tools are missing or do not answer, the server is probably not running. Ask the person to open `agenda`, or to run `agenda serve` to go without the UI. Do not keep the work somewhere else instead.
