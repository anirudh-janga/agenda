-- Versions of a draft that agents propose while it is under review. Revision 1
-- is the plan as it was. Rows are never updated. The final one was copied to
-- waves and stories, and later changes are made there.
CREATE TABLE revisions (
    id         INTEGER PRIMARY KEY,
    plan_id    INTEGER NOT NULL REFERENCES plans (id),
    number     INTEGER NOT NULL,
    author     TEXT NOT NULL,
    summary    TEXT NOT NULL,
    plan       TEXT NOT NULL, -- the whole plan as JSON, or empty for a critique without changes
    final      INTEGER NOT NULL CHECK (final IN (0, 1)),
    created_at INTEGER NOT NULL,
    UNIQUE (plan_id, number),
    CHECK (final = 0 OR plan <> '')
) STRICT;

CREATE UNIQUE INDEX revisions_final ON revisions (plan_id) WHERE final = 1;
