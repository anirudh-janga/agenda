---
name: agenda-task
description: Break an agenda story into tasks and work through them one at a time, keeping each one's status and result up to date. Use when a claimed story has open tasks, when it has none yet, or when new steps turn up along the way.
---

# Working through tasks

Tasks are the steps inside a story. They show the person where you are, and tell the next agent where to continue if you stop. You must hold the story to change them.

## If the story has no tasks

Add them before starting with `update_tasks` and its `add` list. A good task:

- has a result you can point to, such as "Parse dates in the import file"
- takes minutes, not hours
- has `details` when the title alone would leave a choice open

Three to seven is usual. Do not add tasks for testing the acceptance criteria or the post-success checks. `record_checks` covers those, and post-success checks only start after every task is settled. If a plan has such a task, set it to `skipped` with a note.

## One at a time

1. Set the task to `doing` before you start.
2. Do it, and check that it worked before moving on.
3. Set it to `done` with a `note` on the result: what changed and where. One line is enough.

Update as you go rather than all at the end. If you stop halfway, whatever you did not record is lost.

## When things change

- A new step turns up: add it.
- A step is not needed: set it to `skipped` with a note saying why.
- A step grows into something with its own outcome: it is a story. Use `add_stories` or tell the planner.
- A step cannot be done: see "If you cannot go on" in agenda-story.

A story can only be completed when every task is `done` or `skipped`.
