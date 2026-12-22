-- An agent that ran into its provider's usage limit, and when agenda last told
-- it to go on.
ALTER TABLE windows ADD COLUMN limited_until INTEGER;
ALTER TABLE windows ADD COLUMN resumed_at INTEGER;
