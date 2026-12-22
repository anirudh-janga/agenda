CREATE TABLE agents (
    name       TEXT PRIMARY KEY,
    first_seen INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL
) STRICT;

-- One row per recipient. A broadcast is several rows, so each has its own ack.
CREATE TABLE messages (
    id        INTEGER PRIMARY KEY,
    sender    TEXT NOT NULL,
    recipient TEXT NOT NULL,
    subject   TEXT NOT NULL,
    body      TEXT NOT NULL,
    plan_id   INTEGER REFERENCES plans (id),
    story_id  INTEGER REFERENCES stories (id),
    reply_to  INTEGER REFERENCES messages (id),
    sent_at   INTEGER NOT NULL,
    read_at   INTEGER,
    acked_at  INTEGER,
    ack_note  TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX messages_waiting ON messages (recipient, id) WHERE acked_at IS NULL;
