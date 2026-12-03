-- PushBranch holds its result through settlement and command retention.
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
        'run_preview', 'stop_preview', 'file_labels', 'run_action', 'cancel_action_run', 'push_branch'
    )),
    ADD COLUMN push_result bytea CHECK (
        push_result IS NULL OR (
            action = 'push_branch' AND
            coalesce(outcome, staged_outcome, '') IN ('done', 'failed') AND
            octet_length(push_result) BETWEEN 1 AND 517
        )
    ),
    -- This identifies the installation issued for the push. It holds no credential.
    ADD COLUMN push_installation_id bigint CHECK (
        push_installation_id IS NULL OR (action = 'push_branch' AND push_installation_id > 0)
    );
