-- Stage 2, part 6: the three commands of a sign-in attempt. BeginSignIn starts an attempt,
-- SignInInput carries the owner's keys to its program, and CancelSignIn ends it.
ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    ADD CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer', 'answer_request', 'set_level',
        'clone_repository', 'merge_branch', 'read_branch_log',
        'set_choices', 'compact',
        'list_tests', 'run_test_part', 'stop_test_job', 'pack_test_source',
        'begin_sign_in', 'sign_in_input', 'cancel_sign_in'
    ));
