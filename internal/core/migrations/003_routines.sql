CREATE TABLE routines (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    schedule    TEXT NOT NULL,
    timezone    TEXT NOT NULL,
    recipient   TEXT NOT NULL,
    prompt      TEXT NOT NULL,
    created_by  TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    next_run_at INTEGER -- NULL while paused
) STRICT;

CREATE TABLE routine_runs (
    id         INTEGER PRIMARY KEY,
    routine_id INTEGER NOT NULL REFERENCES routines (id) ON DELETE CASCADE,
    due_at     INTEGER NOT NULL,
    message_id INTEGER REFERENCES messages (id) -- NULL when the run was skipped
) STRICT;

CREATE INDEX routine_runs_routine ON routine_runs (routine_id, id);
