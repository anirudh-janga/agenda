---
name: agenda-plan
description: Turn a goal into an agenda plan with waves, stories, acceptance criteria and post-success checks that any model can carry out later. Use when asked to plan software work that takes more than one sitting, such as a feature, a migration, a refactor, infrastructure or operations, or to revise such a plan.
---

# Writing a plan

Someone else will carry this plan out: perhaps a smaller model, perhaps months from now, with no memory of this conversation. **Whatever is not in the plan is lost.** Your job is to make every decision that needs your judgment now.

## Before writing

1. Call `list_plans`. If a plan for this goal exists, extend it (see agenda-wave) rather than starting another. To critique or improve one that is still a draft, use agenda-review: never write a second plan as its next version.
2. Learn what you need: read the code, the tests, the build and deploy setup, the constraints. Do not plan from guesses.
3. Ask the person only what you cannot find out and what would change the plan.

## The plan

- **goal**: the outcome that makes it worthwhile, in a sentence. "Checkout answers within 300 ms at twice today's traffic", not "Make checkout faster".
- **context**: what every worker needs whichever story they take. Where things live, conventions, constraints, environments, decisions already made and why, what is out of scope.
- **repository**: the address of the code and the branch that work starts from, as `git remote -v` shows it. For a plan that exists, use `set_repository`. Attach designs, issues and documents to the plan with `add_link`.
- **waves**: ordered stages that each leave something useful. Put the riskiest unknown early. Stories that need each other's results go in different waves; stories in one wave must not get in each other's way.
- **human checks**: for a wave whose result the person should see, the steps to set it up, look at it, confirm it and clean up. See agenda-wave.

## Each story

A story is one sitting of work for one agent, with one outcome.

- **goal**: what is true afterwards.
- **details**: enough to start without asking anything. The approach, exact files and commands, names and interfaces to use, edge cases, and what not to do. Refer to other stories by what they produce, never as "the previous story".
- **acceptance_criteria**: statements that are plainly true or false. "An expired token returns 401", not "Auth works well".
- **post_success_checks**: how to try the result in the real world, after the criteria pass. Use the thing as its user would.
- **tasks**: the steps in order, when the order or the split matters (see agenda-task). Only steps of the work itself: a task to "run the post-success checks" can never be finished, because those checks start after every task is done.

| Kind | Acceptance criterion | Post-success check |
| --- | --- | --- |
| Feature | Importing the sample file creates 3 orders | Import last month's real export and compare the totals |
| Migration | Every row passes the comparison script | Read traffic runs on the new table for a day without a mismatch |
| Operations | The runbook lists each step with its command | Someone else restores a backup in staging using only the runbook |

## Before sending

Read each story as a stranger who sees only that story and the plan's context. If you would have to ask something, answer it in the text.

Then call `create_plan` once with the whole tree. Leave `activate` out, so it stays a draft, and tell the person it is ready to review. They can activate it in the terminal UI, or you can with `set_plan_status` once they agree. Set `activate` to true only if they asked you to start right away.

## Second opinions

The person may have other agents review the draft. They add revisions to the same plan, and one becomes final. See agenda-review.

## Later

Plans meet reality. Use `edit_story` to sharpen a story, `add_waves` and `add_stories` for new work, and `cancel_story` for work that no longer matters, with the reason. Use `set_plan_status` to pause or archive.
