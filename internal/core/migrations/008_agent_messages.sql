-- Messages are only between agents now. What waits for the person shows on the
-- plan, so close what was sent to them, and pause their reminders until those
-- are given to an agent.
UPDATE messages SET read_at = COALESCE(read_at, unixepoch() * 1000), acked_at = unixepoch() * 1000,
    ack_note = 'Closed by agenda: messages are only between agents now'
    WHERE recipient = 'user' AND acked_at IS NULL;
UPDATE routines SET next_run_at = NULL WHERE recipient = 'user';
