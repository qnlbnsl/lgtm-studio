CREATE TABLE harness_updates (
    update_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    machine_name TEXT NOT NULL,
    command_id TEXT UNIQUE,
    state INT NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 3),
    step INT NOT NULL DEFAULT 1 CHECK (step BETWEEN 1 AND 3),
    from_version TEXT NOT NULL,
    to_version TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    downloaded_at TEXT,
    bundle_since TEXT,
    models_checked_at TEXT,
    ended_at TEXT,
    download_percent INT CHECK (download_percent BETWEEN 0 AND 100),
    agents_total INT NOT NULL DEFAULT 0,
    agents_restarted INT NOT NULL DEFAULT 0,
    PRIMARY KEY (update_id, machine_id)
) STRICT;
CREATE UNIQUE INDEX harness_updates_running ON harness_updates (harness, machine_id) WHERE state = 1;

CREATE TABLE harness_restarts (
    update_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    active INT NOT NULL DEFAULT false,
    deferred INT NOT NULL DEFAULT false,
    PRIMARY KEY (update_id, machine_id, agent_id),
    FOREIGN KEY (update_id, machine_id) REFERENCES harness_updates (update_id, machine_id)
) STRICT;
CREATE UNIQUE INDEX harness_restarts_active ON harness_restarts (machine_id) WHERE active;
