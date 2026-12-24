-- What the person looks at once every story of a wave is finished. Only the
-- person sets the status, and the next wave waits until all have passed.
CREATE TABLE human_checks (
    id           INTEGER PRIMARY KEY,
    wave_id      INTEGER NOT NULL REFERENCES waves (id),
    position     INTEGER NOT NULL,
    instructions TEXT NOT NULL, -- JSON: title, setup, steps, confirm and teardown
    status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'passed', 'failed')),
    note         TEXT NOT NULL DEFAULT '',
    checked_at   INTEGER,
    UNIQUE (wave_id, position)
) STRICT;
