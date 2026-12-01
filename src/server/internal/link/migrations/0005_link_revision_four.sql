ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer'
    ));

-- A settled command loses its payload. Keep the latest instructions hash per
-- agent and require that its start is current when reading it.
CREATE TABLE link_start_instructions (
    machine_id text NOT NULL REFERENCES link_machines (machine_id) ON DELETE CASCADE,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    instructions_sha256 bytea NOT NULL CHECK (octet_length(instructions_sha256) = 32),
    PRIMARY KEY (machine_id, agent_id)
);
