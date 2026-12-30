-- The descriptions of a large map are written by several agents (2026-12-26). Each share is a list
-- of files and routes of one area, or of a few small areas, and one agent at a time describes it.
CREATE TABLE architecture_shares (
    job_id text NOT NULL REFERENCES architecture_jobs (id) ON DELETE CASCADE,
    number integer NOT NULL,
    -- The names of the areas, and the identifiers of the items, one on each line.
    area text NOT NULL,
    items text NOT NULL,
    -- waiting, working, finishing, stopping, done, left or given.
    state text NOT NULL DEFAULT 'waiting',
    -- The state that a stopping share gets when its agent is gone.
    result text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0,
    chat_id text NOT NULL DEFAULT '',
    agent_id text NOT NULL DEFAULT '',
    -- The agents of the earlier attempts, one on each line, whose usage the job counts.
    earlier_agents text NOT NULL DEFAULT '',
    turns_ended integer NOT NULL DEFAULT 0,
    turn_outcome integer NOT NULL DEFAULT 0,
    stalls integer NOT NULL DEFAULT 0,
    missing_at_round integer NOT NULL DEFAULT 0,
    -- When a waiting share may start, and since when a finishing or a stopping one waits.
    since timestamptz NOT NULL,
    -- Why the last attempt ended.
    cause text NOT NULL DEFAULT '',
    PRIMARY KEY (job_id, number)
);
CREATE INDEX architecture_shares_agent ON architecture_shares (agent_id) WHERE agent_id <> '';

-- Why the text of a description was refused after it was saved. It stays until the text is replaced.
ALTER TABLE architecture_descriptions ADD COLUMN refused text NOT NULL DEFAULT '';
-- The version of the rules that judged how far the analysis of a graph got. The server judges a
-- graph of an earlier version again when it starts.
ALTER TABLE architecture_graphs ADD COLUMN rules integer NOT NULL DEFAULT 0;
