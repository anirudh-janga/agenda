---
name: agenda-routines
description: Set up recurring work in agenda on a cron schedule, or carry out a routine that arrived in the inbox. Use for dependency updates, backup checks, log and error reviews, plan reviews, or other software work that should happen again and again at set times.
---

# Routines

A routine sends a prompt to one agent's inbox on a schedule. It does not start an agent. The agent has to be looping (see the agenda skill) to pick it up soon.

## Setting one up

Call `create_routine` with:

- **name**: short and unique.
- **schedule**: minute, hour, day of month, month, weekday. `0 9 * * 1-5` is weekdays at 9:00. `@daily`, `@weekly` and `@every 2h` also work.
- **timezone**: the person's own zone, such as `Europe/Paris`. Ask if you do not know it.
- **to**: the agent that should do it. The person has no inbox, so it cannot remind them directly.
- **prompt**: complete instructions. The agent may remember nothing from last time, so say what to look at, what to produce and where to put it.

Confirm the time with the person using `next_run` from the answer. To try it out, use `run_routine`.

Good prompt: "Go through every active plan. For each one, find the story that has waited longest and say what would move it. Ack with the three most useful next steps as the note." The person reads the note under Routines.

## Carrying one out

It arrives as a message titled "Routine: ...". Do the work first, then ack with a `note` on the result. The note is kept in the routine's history.

Until you ack, later runs are skipped rather than piling up. A run missed while agenda was off arrives once, and says when it was due.

## Looking after them

`list_routines` shows the next run and what came of the latest ones. If runs keep being skipped, nobody is acking them: check with `list_agents` whether the recipient is still around.

Use `edit_routine` to change, pause or resume one. `delete_routine` also removes its history, so pause it if it may be wanted again.
