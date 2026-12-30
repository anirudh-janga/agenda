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

## Reshaping waves

- Rename a wave or change its goal with `edit_wave`.
- Move one or more stories to another wave in the same plan with `move_stories`. Story IDs and codes do not change.
- Remove a wave with `delete_wave`. Pass `move_to_wave_id` to merge its stories and human checks into another wave first; without it, the wave must already be empty. The last wave of a plan cannot be deleted.

## When a plan is not moving

Look at the open wave in `get_plan`:

- **blocked**: read the reason in `get_story`. If you can remove the obstacle, do it, record what changed with `add_note`, then `release_story`. Do the same when the person gives you the answer, with their answer in the note.
- **in_progress** or **verifying** for a long time: check the holder with `list_agents` and send it a message. If it has been gone for a while, claim the story by its ID with `take_over`.
- **todo**: nobody is working. Claim one or tell the person.

## Human checks

Some results have to be seen: how a page looks, how an app feels, what happens on a real phone. For those, give the wave human checks, with `human_checks` in a new plan or with `add_human_checks`. Each one has:

- **setup**: exact commands, folders and URLs to get the result running, from a fresh terminal
- **steps**: what to do and look at, in order
- **confirm**: what the person should see if it is right, specific enough to say no to
- **teardown**: how to stop and clean up everything that setup started

The person is asked when every story in the wave is finished, and the next wave waits for them. So add one only where human eyes are needed, and combine what can be seen in one go.

Plans are written before the result exists. Before you finish the last story of a wave, try the setup and teardown yourself, and correct them with `edit_human_check`.

You cannot record the result, and must not ask the person to skip it. If a check fails, you get a message with what they saw. Fix it with a new story in that wave (`add_stories`), and the person is asked again when it is done.

## Closing a wave

Leave an `add_note` on the plan (`plan_id`) with what the next wave should know: decisions, surprises, what to do differently.
