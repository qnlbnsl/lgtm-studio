-- The commands of action runs (stage 2, part 9, sprint F) and of labels on files (sprint J). Each
-- RunAction, CancelActionRun and FileLabels was refused by the check of its kind before this.
ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer', 'answer_request', 'set_level',
        'clone_repository', 'merge_branch', 'read_branch_log',
        'set_choices', 'compact',
        'list_tests', 'run_test_part', 'stop_test_job', 'pack_test_source',
        'begin_sign_in', 'sign_in_input', 'cancel_sign_in', 'delete_sign_in_credentials',
        'run_preview', 'stop_preview',
        'file_labels',
        'run_action', 'cancel_action_run'
    ));
