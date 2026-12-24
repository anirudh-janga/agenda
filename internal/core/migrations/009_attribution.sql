-- Where the plan's code lives.
ALTER TABLE plans ADD COLUMN repository TEXT NOT NULL DEFAULT '';
ALTER TABLE plans ADD COLUMN branch TEXT NOT NULL DEFAULT '';

-- Pull requests, commits, documents and the like, for a plan or one story.
CREATE TABLE links (
    id       INTEGER PRIMARY KEY,
    plan_id  INTEGER NOT NULL REFERENCES plans (id),
    story_id INTEGER REFERENCES stories (id),
    kind     TEXT NOT NULL CHECK (kind IN ('pull_request', 'commit', 'issue', 'document', 'other')),
    title    TEXT NOT NULL,
    url      TEXT NOT NULL,
    added_by TEXT NOT NULL,
    added_at INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX links_once ON links (plan_id, COALESCE(story_id, 0), url);

-- What is behind an agent's name now. Names are reused, so everything an agent
-- does also gets a copy of this at the time.
CREATE TABLE agent_profiles (
    name       TEXT PRIMARY KEY,
    program    TEXT NOT NULL,
    model      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

ALTER TABLE activity ADD COLUMN program TEXT NOT NULL DEFAULT '';
ALTER TABLE activity ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE revisions ADD COLUMN program TEXT NOT NULL DEFAULT '';
ALTER TABLE revisions ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN updated_by TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN updated_at INTEGER;

-- Fill in what is known about the past: the program of agents that agenda
-- started, and who last changed each task.
INSERT OR IGNORE INTO agent_profiles (name, program, model, updated_at)
    SELECT agent, program, '', opened_at FROM windows ORDER BY id DESC;

UPDATE activity SET program = (SELECT program FROM windows w WHERE w.agent = activity.actor AND w.story_id = activity.story_id LIMIT 1)
WHERE EXISTS (SELECT 1 FROM windows w WHERE w.agent = activity.actor AND w.story_id = activity.story_id);

UPDATE tasks SET (updated_by, updated_at) = (
    SELECT actor, at FROM activity a
    WHERE a.story_id = tasks.story_id AND a.kind = 'task_' || tasks.status AND a.text = tasks.title
    ORDER BY a.id DESC LIMIT 1)
WHERE EXISTS (SELECT 1 FROM activity a
    WHERE a.story_id = tasks.story_id AND a.kind = 'task_' || tasks.status AND a.text = tasks.title);
