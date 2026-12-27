ALTER TABLE harness_installs RENAME TO previous_installs;
CREATE TABLE harness_installs (
    id TEXT PRIMARY KEY REFERENCES link_commands (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    state INT NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 3),
    output BLOB NOT NULL DEFAULT X'' CHECK (octet_length(output) <= 65536),
    CONSTRAINT harness_installs_harness_check
    CHECK (harness IN ('claude', 'codex', 'antigravity', 'cursor', 'opencode'))
) STRICT;

INSERT INTO harness_installs (id, machine_id, harness, state, output)
    SELECT id, machine_id, harness, state, output FROM previous_installs;
DROP TABLE previous_installs;

CREATE UNIQUE INDEX harness_installs_running_pair
    ON harness_installs (machine_id, harness) WHERE state = 1;
