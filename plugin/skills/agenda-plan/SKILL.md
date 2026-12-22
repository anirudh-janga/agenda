---
name: agenda-plan
description: Turn a goal into an agenda plan with waves, stories, acceptance criteria and post-success checks that any model can carry out later. Use when asked to plan a software project, a course of learning, a book, or any goal that takes more than one sitting, or to revise such a plan.
---

# Writing a plan

Someone else will carry this plan out: perhaps a smaller model, perhaps months from now, with no memory of this conversation. **Whatever is not in the plan is lost.** Your job is to make every decision that needs your judgment now.

## Before writing

1. Call `list_plans`. If a plan for this goal exists, extend it (see agenda-wave) rather than starting another.
2. Learn what you need: read the code, the book's contents page, the constraints. Do not plan from guesses.
3. Ask the person only what you cannot find out and what would change the plan.

## The plan

- **goal**: the outcome that makes it worthwhile, in a sentence. "Hold a 15 minute conversation in Spanish by June", not "Learn Spanish".
- **context**: what every worker needs whichever story they take. Where things live, conventions, constraints, time available, decisions already made and why, what is out of scope.
- **waves**: ordered stages that each leave something useful. Put the riskiest unknown early. Stories that need each other's results go in different waves; stories in one wave must not get in each other's way.

## Each story

A story is one sitting of work for one agent, with one outcome.

- **goal**: what is true afterwards.
- **details**: enough to start without asking anything. The approach, exact files or pages or sources, names and interfaces to use, edge cases, and what not to do. Refer to other stories by what they produce, never as "the previous story".
- **acceptance_criteria**: statements that are plainly true or false. "An expired token returns 401", not "Auth works well".
- **post_success_checks**: how to try the result in the real world, after the criteria pass. Use the thing as its user would.
- **tasks**: the steps in order, when the order or the split matters (see agenda-task). Only steps of the work itself: a task to "run the post-success checks" can never be finished, because those checks start after every task is done.

| Kind | Acceptance criterion | Post-success check |
| --- | --- | --- |
| Software | Importing the sample file creates 3 orders | Import last month's real export and compare the totals |
| Reading | Notes answer the three questions in the details | A day later, explain the chapter without the notes |
| Life | Two quotes are written down with prices | The booked fitter confirms the date by phone |

## Before sending

Read each story as a stranger who sees only that story and the plan's context. If you would have to ask something, answer it in the text.

Then call `create_plan` once with the whole tree. Leave `activate` out, so it stays a draft, and tell the person it is ready to review. They can activate it in the terminal UI, or you can with `set_plan_status` once they agree. Set `activate` to true only if they asked you to start right away.

## Later

Plans meet reality. Use `edit_story` to sharpen a story, `add_waves` and `add_stories` for new work, and `cancel_story` for work that no longer matters, with the reason. Use `set_plan_status` to pause or archive.
