-- Stage 1, part 5: the repository commands that clone a tracked repository, merge a project's
-- branch and read the log of a branch.
ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer', 'answer_request', 'set_level',
        'clone_repository', 'merge_branch', 'read_branch_log'
    ));
