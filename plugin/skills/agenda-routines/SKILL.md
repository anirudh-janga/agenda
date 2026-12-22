---
name: agenda-routines
description: Set up recurring work or reminders in agenda on a cron schedule, or carry out a routine that arrived in the inbox. Use for dependency updates, backup checks, log and error reviews, plan reviews, or other software work that should happen again and again at set times.
---

# Routines

A routine sends a prompt to one inbox on a schedule. It does not start an agent. The agent has to be looping (see the agenda skill) to pick it up soon.

## Setting one up

Call `create_routine` with:

- **name**: short and unique.
- **schedule**: minute, hour, day of month, month, weekday. `0 9 * * 1-5` is weekdays at 9:00. `@daily`, `@weekly` and `@every 2h` also work.
- **timezone**: the person's own zone, such as `Europe/Paris`. Ask if you do not know it.
- **to**: the agent that should do it, or `user` for a reminder.
- **prompt**: complete instructions. The agent may remember nothing from last time, so say what to look at, what to produce and who to tell.

Confirm the time with the person using `next_run` from the answer. To try it out, use `run_routine`.

Good prompt: "Go through every active plan. For each one, find the story that has waited longest and say what would move it. Send user one short message with the three most useful next steps."

## Carrying one out

It arrives as a message titled "Routine: ...". Do the work first, then ack with a `note` on the result. The note is kept in the routine's history.

Until you ack, later runs are skipped rather than piling up. A run missed while agenda was off arrives once, and says when it was due.

## Looking after them

`list_routines` shows the next run and what came of the latest ones. If runs keep being skipped, nobody is acking them: check with `list_agents` whether the recipient is still around.

Use `edit_routine` to change, pause or resume one. `delete_routine` also removes its history, so pause it if it may be wanted again.
