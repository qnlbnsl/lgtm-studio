CREATE TABLE requests (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    turn INT NOT NULL CHECK (turn > 0),
    number INT NOT NULL,
    thread_item INT NOT NULL,
    asked_at TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('permission', 'question')),
    body BLOB NOT NULL,
    action INT NOT NULL,
    agent_folder TEXT NOT NULL DEFAULT '',
    open INT NOT NULL DEFAULT true CHECK (open IN (0, 1)),
    outcome INT NOT NULL DEFAULT 0 CHECK (outcome BETWEEN 0 AND 13),
    closed_at TEXT,
    answer BLOB,
    rule_id TEXT,
    command_id TEXT,
    by_tool INT NOT NULL DEFAULT false CHECK (by_tool IN (0, 1)),
    recommendation TEXT,
    rationale TEXT,
    reference_links TEXT NOT NULL DEFAULT '[]' CHECK (json_type(reference_links) = 'array'),
    task_id TEXT,
    sprint_id TEXT,
    statement INT CHECK (statement > 0),
    lead_grant INT NOT NULL DEFAULT 0 CHECK (lead_grant BETWEEN 0 AND 2),
    CHECK (open = (outcome = 0) AND open = (closed_at IS NULL)),
    CONSTRAINT requests_number_check CHECK (number > 0 OR (by_tool AND number = 0)),
    CONSTRAINT requests_action_check CHECK (action BETWEEN 0 AND 8)
) STRICT;

CREATE TABLE permission_rules (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    allow INT NOT NULL CHECK (allow IN (0, 1)),
    action INT NOT NULL CHECK (action BETWEEN 1 AND 5),
    match_kind TEXT NOT NULL CHECK (match_kind IN ('command', 'command_prefix', 'folder', 'host', 'tool')),
    match_text TEXT NOT NULL,
    tool_server TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    from_request_id TEXT NOT NULL,
    removed_at TEXT
) STRICT;

CREATE TABLE permission_settings (
    id INT PRIMARY KEY CHECK (id = 1),
    lead_level INT NOT NULL CHECK (lead_level BETWEEN 1 AND 5),
    worker_level INT NOT NULL CHECK (worker_level BETWEEN 1 AND 5),
    rules_answer INT NOT NULL CHECK (rules_answer IN (0, 1))
) STRICT;

CREATE INDEX requests_open_start ON requests (start_id, number) WHERE open;

CREATE INDEX requests_open_agent ON requests (agent_id) WHERE open;

CREATE INDEX requests_open_project ON requests (project_id) WHERE open;

CREATE INDEX requests_open_machine ON requests (machine_id) WHERE open;

CREATE INDEX requests_closed ON requests (closed_at DESC, id DESC) WHERE NOT open;

CREATE INDEX requests_command ON requests (command_id) WHERE command_id IS NOT NULL;

CREATE UNIQUE INDEX permission_rules_match
    ON permission_rules (project_id, allow, action, match_kind, match_text, tool_server)
    WHERE removed_at IS NULL;
