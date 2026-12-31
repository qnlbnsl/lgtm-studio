CREATE TABLE harness_updates (
    update_id text NOT NULL,
    harness text NOT NULL,
    machine_id text NOT NULL,
    machine_name text NOT NULL,
    command_id text UNIQUE,
    state integer NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 3),
    step integer NOT NULL DEFAULT 1 CHECK (step BETWEEN 1 AND 3),
    from_version text NOT NULL,
    to_version text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    downloaded_at timestamptz,
    bundle_since timestamptz,
    models_checked_at timestamptz,
    ended_at timestamptz,
    download_percent integer CHECK (download_percent BETWEEN 0 AND 100),
    agents_total integer NOT NULL DEFAULT 0,
    agents_restarted integer NOT NULL DEFAULT 0,
    PRIMARY KEY (update_id, machine_id)
);
CREATE UNIQUE INDEX harness_updates_running ON harness_updates (harness, machine_id) WHERE state = 1;

CREATE TABLE harness_restarts (
    update_id text NOT NULL,
    machine_id text NOT NULL,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    active boolean NOT NULL DEFAULT false,
    deferred boolean NOT NULL DEFAULT false,
    PRIMARY KEY (update_id, machine_id, agent_id),
    FOREIGN KEY (update_id, machine_id) REFERENCES harness_updates (update_id, machine_id)
);
CREATE UNIQUE INDEX harness_restarts_active ON harness_restarts (machine_id) WHERE active;
