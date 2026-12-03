-- Stage 2, part 10: the hash of the agent files of each agent's current start, which
-- GetStartFiles checks its reply against, as GetStartInstructions checks the instructions.
CREATE TABLE link_start_files (
    machine_id text NOT NULL REFERENCES link_machines (machine_id) ON DELETE CASCADE,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    files_sha256 bytea NOT NULL CHECK (octet_length(files_sha256) = 32),
    PRIMARY KEY (machine_id, agent_id)
);
