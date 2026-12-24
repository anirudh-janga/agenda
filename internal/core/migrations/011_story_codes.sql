-- A short name for a story, unique within its plan, for people to say and read.
ALTER TABLE stories ADD COLUMN code TEXT NOT NULL DEFAULT '';

-- Number the stories of each plan and spread the numbers over all 20^3 codes.
-- 4567 shares no factor with 8000, so different numbers give different codes.
UPDATE stories SET code =
    substr('BCDFGHJKLMNPQRSTVWXZ', n.n / 400 + 1, 1) ||
    substr('BCDFGHJKLMNPQRSTVWXZ', n.n / 20 % 20 + 1, 1) ||
    substr('BCDFGHJKLMNPQRSTVWXZ', n.n % 20 + 1, 1)
FROM (SELECT s.id, (ROW_NUMBER() OVER (PARTITION BY w.plan_id ORDER BY s.id) + w.plan_id * 31) * 4567 % 8000 AS n
    FROM stories s JOIN waves w ON w.id = s.wave_id) AS n
WHERE n.id = stories.id;
