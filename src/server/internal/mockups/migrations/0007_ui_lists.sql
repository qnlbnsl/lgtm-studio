-- One server sweep walks these lists. The call identifier stays with the
-- current state until its result commits, including across a restart.
CREATE TABLE ui_lists (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    team_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    role TEXT NOT NULL,
    tool TEXT NOT NULL,
    list_id TEXT NOT NULL,
    request BYTEA NOT NULL,
    call_id TEXT NOT NULL,
    progress BYTEA NOT NULL,
    status TEXT NOT NULL DEFAULT 'queued',
    staged INTEGER NOT NULL DEFAULT 0,
    last_turn BIGINT NOT NULL DEFAULT 0,
    ready_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (project_id,agent_id,list_id)
);
CREATE INDEX ui_lists_ready ON ui_lists(status,ready_at);
CREATE INDEX ui_lists_pending ON ui_lists(agent_id,status);
CREATE INDEX ui_lists_team ON ui_lists(team_id,last_turn);

-- Keep the actual check digest for the Import lead's delivery gate.
ALTER TABLE ui_items ADD COLUMN valid_digest BYTEA;
UPDATE ui_items SET valid_digest=checked_digest WHERE checked;

-- Only the last pair of comparison results belongs to a state. Decisions
-- remain in ui_evidence and are read again on every check.
ALTER TABLE ui_items ADD COLUMN comparisons BYTEA;

-- A completed check and its compact answer commit together. A restarted
-- sweep reads any answers that were ahead of the list cursor.
CREATE TABLE ui_list_results (
    list_id TEXT NOT NULL REFERENCES ui_lists(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    answer BYTEA NOT NULL,
    PRIMARY KEY (list_id, ordinal)
);
