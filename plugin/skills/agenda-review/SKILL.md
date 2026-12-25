---
name: agenda-review
description: Critique, improve or finalize a draft agenda plan. Use when asked to review a plan, give a second opinion on it, write a better version of it, merge the revisions of several agents, or settle on the final plan. Keeps every version in the same plan.
---

# Reviewing a plan

A draft can be reviewed by several agents, often different models. Each one adds a **revision** to the same plan. Revision 1 is the original. **Never create a second plan, such as "Plan (v2)", as a version of this one.**

## Propose a revision

1. Call `get_plan` to see which revisions exist, and `get_revision` with number 1 to read the original in full.
2. If you are asked for an independent opinion, form it before you read the revisions of others.
3. Check the plan against the code and the facts, not only against itself. Look for missing work, wrong order, vague acceptance criteria, stories too big for one sitting, and anything a worker would have to ask about.
4. Call `propose_revision`. The summary is your critique: what is wrong, what you changed and why. Give the whole improved plan with it, not only the parts you changed. Without a plan, it is recorded as a critique only.

Write the plan the way agenda-plan describes. While a draft is under review, it cannot be edited directly.

If somebody already made a separate plan that is really a version of this one, pass its ID as `from_plan_id` in place of the plan. It becomes a revision here, and the separate draft is archived.

## Make it final

Only do this when the person asks for it.

1. Read every revision with `get_revision`, critiques too.
2. Decide on each point. Adopt what makes the plan better, and reject what does not.
3. Call `finalize_plan` with the number of the latest revision you read. It is refused if a newer one has come in. Give one of:
   - the whole merged plan, with a summary of what you took from which revision, and what you rejected and why
   - the number of a revision to adopt as it is
4. Tell the person it is ready, and activate it with `set_plan_status` once they agree.

The final revision replaces the draft, and its stories get new IDs. If one revision is nearly right, adopt it and then make the small changes with the edit tools. That saves writing out the whole plan again.

## After that

The plan takes no more revisions. Change the final version in place: `edit_story`, `add_stories`, `add_waves` and `cancel_story`.
