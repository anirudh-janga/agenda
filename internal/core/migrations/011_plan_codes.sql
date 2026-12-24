-- A short name for a plan, for people to say and read. It is made from the
-- title, so the code that applies this file fills in the plans of the past.
ALTER TABLE plans ADD COLUMN code TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX plans_code ON plans (code) WHERE code <> '';
