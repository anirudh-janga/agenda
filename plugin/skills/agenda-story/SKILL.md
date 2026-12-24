---
name: agenda-story
description: Claim an agenda story and carry it to done, with evidence for each acceptance criterion and a real-world test at the end. Use when asked to do a story, take the next piece of work from agenda, or resume one that was blocked or left unfinished.
---

# Carrying out a story

## 1. Claim

Call `claim_story`. With no arguments it gives you the next one available, or the one you already hold. Pass `story_id` for a particular one.

If the brief asks you to, call `introduce_self` with your program and model first.

Read the whole brief before starting: the plan's context, the story's details, the repository, and the notes from earlier workers. Notes are newer than the plan, so where they disagree, trust the notes.

## 2. Do the work

- Work through the tasks as agenda-task describes, and keep them current.
- Stay inside the story. If you find other work that is needed, tell the planner or use `add_stories`, rather than doing it quietly.
- Use `add_note` for what the next worker could not guess: a decision and its reason, a trap, where something lives.

## 3. Prove it

Test each acceptance criterion, then call `record_checks` with what you saw as evidence: a command and its output, a link, a measurement, the person's own words. "Done" and "looks good" are not evidence.

Record a failure as a failure. If a criterion turns out to be wrong, say so to the planner. Do not bend the evidence to fit it.

## 4. Complete

Call `complete_story` with a summary for someone who was not there: what was done and where the result is. If it is refused, it lists what is missing.

Attach what you produced with `add_link` and the `story_id`: the pull request, the commits if there is none, and any document or issue that belongs to it. Leave passwords and tokens out of addresses. `remove_link` takes back a wrong one.

## 5. Try it in the real world

The story is now `verifying`. Carry out each post-success check for real and record it with `record_checks`. When the last one passes, the story is done. If one fails, the story goes back to in progress: fix it, complete it again, and repeat the check.

Some checks take time or need the person. For those that need the person, ask in your own conversation if they are there. Otherwise call `block_story` with exactly what to try and what to report. Once they answer, claim the story again by its ID, complete it again and record the result with their words as evidence. While you wait you can claim another story.

## If you cannot go on

Call `block_story` with what you tried and what you need, as a question that can be answered. The story is marked as needing the person, the planner gets a message, and you are free to take another story. When the answer arrives in your inbox, claim the story again by its ID.

If you have to stop for another reason, `add_note` with where you got to, then `release_story` so someone else can continue.
