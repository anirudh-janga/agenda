-- Where the plan's work happens. Only the person sets it, because agents are
-- started there.
ALTER TABLE plans ADD COLUMN folder TEXT NOT NULL DEFAULT '';

-- Terminal windows that agenda opened, one agent in each.
CREATE TABLE windows (
    id         INTEGER PRIMARY KEY,
    plan_id    INTEGER NOT NULL REFERENCES plans (id),
    story_id   INTEGER NOT NULL REFERENCES stories (id),
    agent      TEXT NOT NULL,
    program    TEXT NOT NULL,
    session    TEXT NOT NULL DEFAULT '', -- the terminal's own IDs, empty until it is open
    tab        TEXT NOT NULL DEFAULT '',
    block      TEXT NOT NULL DEFAULT '',
    label      TEXT NOT NULL DEFAULT '',
    opened_at  INTEGER NOT NULL,
    closed_at  INTEGER
) STRICT;

CREATE UNIQUE INDEX windows_open ON windows (story_id) WHERE closed_at IS NULL;
