CREATE TABLE harness_installs (
    id text PRIMARY KEY REFERENCES link_commands (id) ON DELETE CASCADE,
    machine_id text NOT NULL,
    harness text NOT NULL CHECK (harness IN ('claude', 'codex', 'antigravity')),
    state smallint NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 3),
    output bytea NOT NULL DEFAULT '' CHECK (octet_length(output) <= 65536)
);

CREATE UNIQUE INDEX harness_installs_running_pair
    ON harness_installs (machine_id, harness) WHERE state = 1;
