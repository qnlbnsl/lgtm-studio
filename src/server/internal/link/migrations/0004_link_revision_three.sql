ALTER TABLE link_connections
    ADD COLUMN fresh_report_after bigint NOT NULL DEFAULT 0 CHECK (fresh_report_after >= 0),
    ADD COLUMN agent_starts_received boolean NOT NULL DEFAULT false,
    ADD COLUMN repository_root_received boolean NOT NULL DEFAULT false;

ALTER TABLE link_machines
    ADD COLUMN history_first_frame_pending boolean NOT NULL DEFAULT false;

ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository'
    ));
