CREATE TABLE action_runs (
    id TEXT PRIMARY KEY CHECK (id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    project_id TEXT CHECK (project_id <> ''),
    repository_id TEXT NOT NULL CHECK (repository_id <> ''),
    path TEXT NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 512),
    name TEXT NOT NULL CHECK (octet_length(name) <= 512),
    "commit" TEXT NOT NULL CHECK ("commit" REGEXP '^([0-9a-f]{40}|[0-9a-f]{64})$'),
    branch TEXT NOT NULL CHECK (octet_length(branch) <= 255),
    machine_id TEXT NOT NULL CHECK (machine_id <> ''),
    checkout_path TEXT NOT NULL CHECK (checkout_path <> ''),
    role INT NOT NULL DEFAULT 0 CHECK (role BETWEEN 0 AND 2),
    starter TEXT NOT NULL CHECK (starter IN ('owner', 'agent', 'trigger')),
    starter_agent_id TEXT,
    trigger TEXT NOT NULL DEFAULT '' CHECK (trigger IN ('', 'push', 'pull_request', 'schedule', 'nightly')),
    state INT NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 6),
    sent INT NOT NULL DEFAULT false CHECK (sent IN (0, 1)),
    cancel_sent INT NOT NULL DEFAULT false CHECK (cancel_sent IN (0, 1)),
    reason TEXT NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 512),
    tests BLOB,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    started_at TEXT,
    ended_at TEXT,
    notice_pending INT NOT NULL DEFAULT false CHECK (notice_pending IN (0, 1)),
    event_name TEXT NOT NULL DEFAULT '',
    event_payload BLOB,
    attempt INT NOT NULL DEFAULT 1 CHECK (attempt IN (1, 2)),
    workflow_name TEXT NOT NULL DEFAULT '',
    concurrency_group TEXT NOT NULL DEFAULT '',
    cancel_in_progress INT NOT NULL DEFAULT false CHECK (cancel_in_progress IN (0, 1)),
    retry_of TEXT REFERENCES action_runs (id) ON DELETE SET NULL,
    CONSTRAINT action_runs_starter CHECK ((starter = 'agent') = (starter_agent_id IS NOT NULL)),
    CONSTRAINT action_runs_trigger CHECK ((starter = 'trigger') = (trigger <> '')),
    CONSTRAINT action_runs_ended CHECK ((state >= 3) = (ended_at IS NOT NULL))
) STRICT;

CREATE TABLE action_run_jobs (
    run_id TEXT NOT NULL REFERENCES action_runs (id) ON DELETE CASCADE,
    job INT NOT NULL CHECK (job BETWEEN 0 AND 63),
    id TEXT NOT NULL CHECK (octet_length(id) <= 512),
    name TEXT NOT NULL CHECK (octet_length(name) <= 512),
    PRIMARY KEY (run_id, job)
) STRICT;

CREATE TABLE action_run_steps (
    run_id TEXT NOT NULL,
    job INT NOT NULL,
    step INT NOT NULL CHECK (step BETWEEN 0 AND 63),
    name TEXT NOT NULL CHECK (octet_length(name) <= 512),
    state INT NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 7),
    exit_code INT,
    started_at TEXT,
    ended_at TEXT,
    PRIMARY KEY (run_id, job, step),
    FOREIGN KEY (run_id, job) REFERENCES action_run_jobs (run_id, job) ON DELETE CASCADE
) STRICT;

CREATE TABLE action_files (
    scope TEXT NOT NULL CHECK (scope <> ''),
    path TEXT NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 512),
    name TEXT NOT NULL CHECK (octet_length(name) <= 512),
    trigger_lines TEXT NOT NULL CHECK (json_array_length(trigger_lines) <= 32) CHECK (json_type(trigger_lines) = 'array'),
    workflow_options BLOB,
    PRIMARY KEY (scope, path)
) STRICT;

CREATE TABLE action_listings (
    scope TEXT PRIMARY KEY CHECK (scope <> ''),
    listed_at TEXT NOT NULL
) STRICT;

CREATE TABLE action_triggers (
    key TEXT PRIMARY KEY CHECK (octet_length(key) BETWEEN 1 AND 1024),
    handled_at TEXT NOT NULL DEFAULT (lgtm_now()),
    event_commit TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX action_runs_project ON action_runs (project_id, created_at DESC, id DESC) WHERE project_id IS NOT NULL;

CREATE INDEX action_runs_repository ON action_runs (repository_id, created_at DESC, id DESC) WHERE project_id IS NULL;

CREATE INDEX action_runs_open ON action_runs (machine_id, created_at, id) WHERE state <= 2;

CREATE INDEX action_runs_notice ON action_runs (ended_at, id) WHERE notice_pending;

CREATE INDEX action_runs_concurrency ON action_runs
    (repository_id, concurrency_group, created_at, id)
    WHERE concurrency_group <> '';
