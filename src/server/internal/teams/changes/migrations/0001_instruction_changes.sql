-- The changes that the owner applied to the instructions of agents. Every edit, revert and
-- withdrawal is a new revision, and the newest revision is in force. An empty text withdraws.
CREATE TABLE instruction_changes (
    change_id text NOT NULL,
    revision integer NOT NULL CHECK (revision >= 1),
    suggestion text NOT NULL,
    text text NOT NULL,
    -- Empty for every repository.
    repository_id text NOT NULL DEFAULT '',
    -- The identifier of the agent profile, or empty for every profile.
    profile text NOT NULL DEFAULT '',
    saved_at timestamptz NOT NULL,
    PRIMARY KEY (change_id, revision)
);

-- The starts whose instructions a revision belongs to. received_at is set when the machine fetched
-- the instructions of the start. left_out marks a start whose instructions had no room for it.
CREATE TABLE instruction_change_starts (
    change_id text NOT NULL,
    revision integer NOT NULL,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    left_out boolean NOT NULL DEFAULT false,
    received_at timestamptz,
    PRIMARY KEY (start_id, change_id)
);
CREATE INDEX instruction_change_starts_change ON instruction_change_starts (change_id, revision);
