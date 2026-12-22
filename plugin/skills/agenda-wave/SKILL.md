---
name: agenda-wave
description: Add, review or close a wave, one stage of an agenda plan. Use when adding work to an existing plan, when a wave has just finished and the next one opens, or when checking why a plan is not moving.
---

# Working on a wave

A wave is one stage of a plan. Its stories can be done in parallel. The next wave stays locked until every story here is `done` or `cancelled`, including post-success checks.

## When a wave opens

Look before anyone starts. The plan was written before the last wave taught you anything.

1. Call `get_plan` for the outline and the summaries of finished stories.
2. Call `get_story` for each story in the open wave. Read its notes too, since they come from the whole plan.
3. Fix what has gone stale with `edit_story`: changed names, decisions that went another way, better details.
4. Use `add_stories` for work that turned out to be missing, and `cancel_story` for work that is no longer needed.

## Adding work

- Same stage and independent of the others: `add_stories` to that wave.
- Depends on results from the last wave: `add_waves`.

Adding work to a finished plan makes it active again, which suits ongoing work such as dependency upgrades. Write stories the way agenda-plan describes. A worker sees only the story, the plan's context and the notes.

Adding a story to an earlier wave locks the later ones again until it is done.

## When a plan is not moving

Look at the open wave in `get_plan`:

- **blocked**: read the reason in `get_story`. If you can remove the obstacle, do it, record what changed with `add_note`, then `release_story`.
- **in_progress** or **verifying** for a long time: check the holder with `list_agents` and send it a message. If it has been gone for a while, claim the story by its ID with `take_over`.
- **todo**: nobody is working. Claim one or tell the person.

## Closing a wave

Leave an `add_note` on the plan (`plan_id`) with what the next wave should know: decisions, surprises, what to do differently.
