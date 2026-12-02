-- Stage 1, part 2: the commands that answer a request and set the level of a living session.
ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer', 'answer_request', 'set_level'
    ));
