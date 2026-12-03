-- Stage 2, part 9, sprint G: the two commands of previews. RunPreview starts a preview's command in
-- a checkout, and StopPreviewCommand stops it.
ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer', 'answer_request', 'set_level',
        'clone_repository', 'merge_branch', 'read_branch_log',
        'set_choices', 'compact',
        'list_tests', 'run_test_part', 'stop_test_job', 'pack_test_source',
        'begin_sign_in', 'sign_in_input', 'cancel_sign_in',
        'run_preview', 'stop_preview'
    ));
