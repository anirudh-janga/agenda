-- Times are Unix milliseconds. Positions order siblings, starting at 1.
CREATE TABLE plans (
    id         INTEGER PRIMARY KEY,
    title      TEXT NOT NULL,
    goal       TEXT NOT NULL,
    context    TEXT NOT NULL,
    kind       TEXT NOT NULL,
    status     TEXT NOT NULL CHECK (status IN ('draft', 'active', 'paused', 'done', 'archived')),
    created_by TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE waves (
    id       INTEGER PRIMARY KEY,
    plan_id  INTEGER NOT NULL REFERENCES plans (id),
    position INTEGER NOT NULL,
    title    TEXT NOT NULL,
    goal     TEXT NOT NULL,
    UNIQUE (plan_id, position)
) STRICT;

CREATE TABLE stories (
    id             INTEGER PRIMARY KEY,
    wave_id        INTEGER NOT NULL REFERENCES waves (id),
    position       INTEGER NOT NULL,
    title          TEXT NOT NULL,
    goal           TEXT NOT NULL,
    details        TEXT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'todo'
        CHECK (status IN ('todo', 'in_progress', 'blocked', 'verifying', 'done', 'cancelled')),
    assignee       TEXT NOT NULL DEFAULT '',
    blocked_reason TEXT NOT NULL DEFAULT '',
    summary        TEXT NOT NULL DEFAULT '',
    started_at     INTEGER,
    completed_at   INTEGER,
    UNIQUE (wave_id, position)
) STRICT;

CREATE TABLE checks (
    id         INTEGER PRIMARY KEY,
    story_id   INTEGER NOT NULL REFERENCES stories (id),
    kind       TEXT NOT NULL CHECK (kind IN ('acceptance', 'post_success')),
    position   INTEGER NOT NULL,
    text       TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'passed', 'failed')),
    evidence   TEXT NOT NULL DEFAULT '',
    checked_by TEXT NOT NULL DEFAULT '',
    checked_at INTEGER,
    UNIQUE (story_id, kind, position)
) STRICT;

CREATE TABLE tasks (
    id       INTEGER PRIMARY KEY,
    story_id INTEGER NOT NULL REFERENCES stories (id),
    position INTEGER NOT NULL,
    title    TEXT NOT NULL,
    details  TEXT NOT NULL,
    status   TEXT NOT NULL DEFAULT 'todo' CHECK (status IN ('todo', 'doing', 'done', 'skipped')),
    note     TEXT NOT NULL DEFAULT '',
    UNIQUE (story_id, position)
) STRICT;

-- What happened, in order. Never updated or deleted.
CREATE TABLE activity (
    id       INTEGER PRIMARY KEY,
    plan_id  INTEGER NOT NULL REFERENCES plans (id),
    story_id INTEGER REFERENCES stories (id),
    actor    TEXT NOT NULL,
    kind     TEXT NOT NULL,
    text     TEXT NOT NULL,
    at       INTEGER NOT NULL
) STRICT;

CREATE INDEX activity_plan ON activity (plan_id, id);
CREATE INDEX activity_story ON activity (story_id, id);
