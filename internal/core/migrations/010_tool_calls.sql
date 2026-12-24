-- How often each agent called each tool, by the server's local day. Counts
-- rather than one row per call, because agents check their inbox all day.
CREATE TABLE tool_calls (
    day     TEXT NOT NULL, -- YYYY-MM-DD
    agent   TEXT NOT NULL,
    tool    TEXT NOT NULL,
    calls   INTEGER NOT NULL,
    refused INTEGER NOT NULL, -- of the calls, those that ended in an error
    PRIMARY KEY (day, agent, tool)
) STRICT, WITHOUT ROWID;
