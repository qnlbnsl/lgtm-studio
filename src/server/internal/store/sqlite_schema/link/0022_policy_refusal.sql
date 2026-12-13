CREATE TABLE link_machines (
    machine_id TEXT PRIMARY KEY,
    event_mark INT NOT NULL DEFAULT 0 CHECK (event_mark >= 0),
    stream_generation INT NOT NULL DEFAULT 0,
    admitted_run_id TEXT,
    ready_run_id TEXT,
    history_first_frame_pending INT NOT NULL DEFAULT false CHECK (history_first_frame_pending IN (0, 1))
) STRICT;

CREATE TABLE link_connections (
    machine_id TEXT PRIMARY KEY,
    stream_id TEXT NOT NULL UNIQUE,
    generation INT NOT NULL,
    connected_at TEXT NOT NULL,
    last_heard_at TEXT NOT NULL,
    address TEXT NOT NULL DEFAULT '',
    cpu_percent INT CHECK (cpu_percent BETWEEN 0 AND 100),
    memory_percent INT CHECK (memory_percent BETWEEN 0 AND 100),
    facts_received INT NOT NULL DEFAULT false CHECK (facts_received IN (0, 1)),
    harnesses_received INT NOT NULL DEFAULT false CHECK (harnesses_received IN (0, 1)),
    fresh_report_after INT NOT NULL DEFAULT 0 CHECK (fresh_report_after >= 0),
    agent_starts_received INT NOT NULL DEFAULT false CHECK (agent_starts_received IN (0, 1)),
    repository_root_received INT NOT NULL DEFAULT false CHECK (repository_root_received IN (0, 1)),
    start_agent_policy_version INT NOT NULL DEFAULT 0,
    generate_text_policy_version INT NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE link_commands (
    id TEXT NOT NULL UNIQUE,
    machine_id TEXT NOT NULL,
    action TEXT NOT NULL,
    payload BLOB,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    attempt INT NOT NULL DEFAULT 1,
    sent_stream_id TEXT,
    dispatched INT NOT NULL DEFAULT false CHECK (dispatched IN (0, 1)),
    finished_at TEXT,
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    outcome TEXT,
    handoff_started INT NOT NULL DEFAULT false CHECK (handoff_started IN (0, 1)),
    staged_outcome TEXT,
    staged_event_number INT,
    failed_request_until TEXT,
    push_result BLOB CHECK (
        push_result IS NULL OR (
            action = 'push_branch' AND
            coalesce(outcome, staged_outcome, '') IN ('done', 'failed') AND
            octet_length(push_result) BETWEEN 1 AND 517
        )
    ),
    push_installation_id INT CHECK (
        push_installation_id IS NULL OR (action = 'push_branch' AND push_installation_id > 0)
    ),
    requires_git_remote INT NOT NULL DEFAULT false CHECK (requires_git_remote IN (0, 1)),
    policy_refused INT NOT NULL DEFAULT false CHECK (policy_refused IN (0, 1)),
    CONSTRAINT link_commands_attempt_range CHECK (attempt BETWEEN 1 AND 4294967295),
    CONSTRAINT link_commands_unassigned CHECK (sent_stream_id IS NOT NULL OR (attempt = 1 AND NOT dispatched)),
    CONSTRAINT link_commands_state_outcome CHECK (action <> 'set_state' OR outcome NOT IN ('expired', 'timed_out')),
    CONSTRAINT link_commands_terminal_pair CHECK (
        (outcome IS NULL AND finished_at IS NULL AND payload IS NOT NULL)
        OR (outcome IS NOT NULL AND finished_at IS NOT NULL AND payload IS NULL)
    ),
    CONSTRAINT link_commands_outcome CHECK (
        outcome IN ('done', 'failed', 'expired', 'unsupported', 'interrupted', 'timed_out', 'removed', 'history_restored')
    ),
    CONSTRAINT link_commands_stage CHECK (
        (staged_outcome IS NULL AND staged_event_number IS NULL)
        OR (
            staged_outcome IS NOT NULL AND staged_event_number IS NOT NULL
            AND staged_event_number > 0
            AND staged_outcome IN ('done', 'failed', 'expired', 'unsupported', 'interrupted')
            AND (action <> 'set_state' OR staged_outcome <> 'expired')
            AND dispatched AND sent_stream_id IS NOT NULL AND sent_stream_id <> ''
            AND outcome IS NULL AND finished_at IS NULL AND payload IS NOT NULL
        )
    ),
    CONSTRAINT link_commands_failed_request CHECK (
        failed_request_until IS NULL
        OR (outcome IS NOT NULL AND outcome = 'history_restored'
            AND action IN ('scan_harnesses', 'restart')
            AND finished_at IS NOT NULL AND finished_at < failed_request_until)
    ),
    CONSTRAINT link_commands_action CHECK (action IN (
        'scan_harnesses', 'set_state', 'restart', 'look_at_folder',
        'start_agent', 'prompt', 'cancel_turn', 'stop_agent', 'describe_harness', 'make_repository',
        'steer', 'answer_request', 'set_level',
        'clone_repository', 'merge_branch', 'read_branch_log',
        'set_choices', 'compact',
        'list_tests', 'run_test_part', 'stop_test_job', 'pack_test_source',
        'begin_sign_in', 'sign_in_input', 'cancel_sign_in', 'delete_sign_in_credentials',
        'run_preview', 'stop_preview', 'file_labels', 'run_action', 'cancel_action_run', 'push_branch',
        'close_when_idle', 'scan_folder', 'list_children', 'make_signing_key'
    )),
    CONSTRAINT link_commands_result_dispatched CHECK (
     CASE WHEN outcome='history_restored' THEN handoff_started AND action<>'set_state'
     ELSE dispatched OR outcome IS NULL OR outcome IN ('timed_out','removed')
          OR (outcome='failed' AND policy_refused)
     END
    )
) STRICT;

CREATE TABLE link_runs (
    machine_id TEXT NOT NULL REFERENCES link_machines (machine_id) ON DELETE CASCADE,
    run_id TEXT NOT NULL,
    replay_through INT NOT NULL CHECK (replay_through >= 0),
    PRIMARY KEY (machine_id, run_id)
) STRICT;

CREATE TABLE link_start_instructions (
    machine_id TEXT NOT NULL REFERENCES link_machines (machine_id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    instructions_sha256 BLOB NOT NULL CHECK (octet_length(instructions_sha256) = 32),
    PRIMARY KEY (machine_id, agent_id)
) STRICT;

CREATE TABLE link_start_files (
    machine_id TEXT NOT NULL REFERENCES link_machines (machine_id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    files_sha256 BLOB NOT NULL CHECK (octet_length(files_sha256) = 32),
    PRIMARY KEY (machine_id, agent_id)
) STRICT;

CREATE TABLE harness_installs (
    id TEXT PRIMARY KEY REFERENCES link_commands (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    state INT NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 3),
    output BLOB NOT NULL DEFAULT X'' CHECK (octet_length(output) <= 65536),
    CONSTRAINT harness_installs_harness_check
    CHECK (harness IN ('claude', 'codex', 'antigravity', 'cursor'))
) STRICT;

CREATE INDEX link_commands_finished
    ON link_commands (finished_at, machine_id, seq) WHERE outcome IS NOT NULL;

CREATE INDEX link_commands_pending
    ON link_commands (machine_id, seq) WHERE outcome IS NULL AND staged_outcome IS NULL;

CREATE INDEX link_commands_expirable
    ON link_commands (expires_at, machine_id, seq)
    WHERE outcome IS NULL AND staged_outcome IS NULL AND action <> 'set_state';

CREATE INDEX link_commands_staged
    ON link_commands (machine_id, staged_event_number, seq) WHERE staged_event_number IS NOT NULL;

CREATE INDEX link_commands_failed_request_due
    ON link_commands (failed_request_until, machine_id, seq) WHERE failed_request_until IS NOT NULL;

CREATE UNIQUE INDEX harness_installs_running_pair
    ON harness_installs (machine_id, harness) WHERE state = 1;

CREATE INDEX link_commands_git_remote_pending ON link_commands (machine_id, seq)
WHERE requires_git_remote AND outcome IS NULL AND staged_outcome IS NULL;
