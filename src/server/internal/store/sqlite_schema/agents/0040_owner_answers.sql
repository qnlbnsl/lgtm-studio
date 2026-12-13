CREATE TABLE agents (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    name TEXT NOT NULL,
    harness TEXT NOT NULL,
    model_id TEXT CHECK (model_id <> ''),
    effort_id TEXT CHECK (effort_id <> ''),
    permission_level INT NOT NULL,
    state TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    start_id TEXT CHECK (start_id <> ''),
    run_id TEXT,
    session_id TEXT,
    mode_id TEXT,
    active_turn INT,
    last_turn INT NOT NULL,
    holds_folder INT NOT NULL CHECK (holds_folder IN (0, 1)),
    failure_reason TEXT,
    failure_before_start INT NOT NULL DEFAULT false CHECK (failure_before_start IN (0, 1)),
    started_at TEXT,
    last_output_at TEXT,
    last_item_number INT NOT NULL,
    thread_revision INT NOT NULL,
    state_thread_revision INT NOT NULL,
    start_turn INT NOT NULL DEFAULT 1 CHECK (start_turn BETWEEN 1 AND last_item_number),
    role TEXT NOT NULL DEFAULT 'lead',
    started_by_agent_id TEXT REFERENCES agents (id),
    task TEXT,
    branch TEXT,
    worktree_path TEXT,
    last_answer_turn INT,
    stalled_turn INT,
    lost_at TEXT,
    resume_mark TEXT,
    start_without_turn INT NOT NULL DEFAULT false CHECK (start_without_turn IN (0, 1)),
    requested_level INT,
    level_command_id TEXT,
    level_ceiling INT,
    level_previous_command_id TEXT,
    requested_model_id TEXT,
    requested_effort_id TEXT,
    choices_command_id TEXT,
    context_used_tokens INT,
    context_window_tokens INT,
    context_observed_at TEXT,
    context_event_number INT,
    sign_in_id TEXT,
    sign_in_revision INT,
    sign_in_renewal TEXT,
    checkout_folder_id TEXT,
    run_mode INT NOT NULL DEFAULT 1 CHECK (run_mode IN (1, 2)),
    start_mode INT NOT NULL DEFAULT 1 CHECK (start_mode IN (1, 2)),
    writer_fence INT NOT NULL DEFAULT 0 CHECK (writer_fence >= 0),
    writer_closed INT NOT NULL DEFAULT false CHECK (writer_closed IN (0, 1)),
    terminal_id TEXT,
    terminal_state INT NOT NULL DEFAULT 0 CHECK (terminal_state BETWEEN 0 AND 5),
    terminal_run_id TEXT,
    handoff_mode INT CHECK (handoff_mode IN (1, 2)),
    handoff_stop_id TEXT,
    handoff_closing INT NOT NULL DEFAULT false CHECK (handoff_closing IN (0, 1)),
    handoff_replacement INT NOT NULL DEFAULT false CHECK (handoff_replacement IN (0, 1)),
    run_mode_change INT NOT NULL DEFAULT 1 CHECK (run_mode_change BETWEEN 1 AND 3),
    run_mode_change_cause TEXT CHECK (octet_length(run_mode_change_cause) BETWEEN 1 AND 1024),
    handoff_release_start TEXT,
    handoff_release_by TEXT,
    handoff_release_stops INT NOT NULL DEFAULT 0 CHECK (handoff_release_stops >= 0),
    usage_hold_account_id TEXT,
    usage_hold_until TEXT,
    observed_model_id TEXT CHECK (octet_length(observed_model_id) BETWEEN 1 AND 128),
    observed_effort_id TEXT CHECK (octet_length(observed_effort_id) BETWEEN 1 AND 128),
    terminal_dialog_text TEXT CHECK (octet_length(terminal_dialog_text) <= 2048),
    terminal_waiting_since TEXT,
    terminal_dialog_shown INT NOT NULL DEFAULT false CHECK (terminal_dialog_shown IN (0, 1)),
    level_waits INT NOT NULL DEFAULT false CHECK (level_waits IN (0, 1)),
    model_selection BLOB,
    owner_harness_default INT NOT NULL DEFAULT false CHECK (owner_harness_default IN (0, 1)),
    CONSTRAINT agents_permission CHECK (permission_level BETWEEN 1 AND 5),
    CONSTRAINT agents_state CHECK (state IN ('starting', 'working', 'idle', 'failed', 'stopped')),
    CONSTRAINT agents_active_turn CHECK (
        (state = 'working') = (active_turn IS NOT NULL)
        AND (active_turn IS NULL OR active_turn = last_turn)
    ),
    CONSTRAINT agents_failure CHECK (
        (state = 'failed') = (failure_reason IS NOT NULL)
        AND (state = 'failed' OR NOT failure_before_start)
    ),
    CONSTRAINT agents_counters CHECK (
        last_turn > 0 AND last_item_number >= last_turn
        AND thread_revision > 0
        AND state_thread_revision BETWEEN 1 AND thread_revision
    ),
    CONSTRAINT agents_resume_mark CHECK (
        resume_mark IS NULL OR (state = 'failed' AND resume_mark IN ('with_turn', 'without_turn'))
    ),
    CONSTRAINT agents_requested_level CHECK (
        (requested_level IS NULL) = (level_command_id IS NULL)
        AND (requested_level IS NULL OR requested_level BETWEEN 1 AND 5)
        AND (level_command_id IS NULL OR level_command_id <> '')
    ),
    CONSTRAINT agents_level_ceiling CHECK (
        (level_ceiling IS NULL) = (level_previous_command_id IS NULL)
        AND (level_ceiling IS NULL OR (requested_level IS NOT NULL AND level_ceiling BETWEEN 1 AND 5))
        AND (level_previous_command_id IS NULL OR level_previous_command_id <> '')
    ),
    CONSTRAINT agents_requested_choices CHECK (
        (requested_model_id IS NOT NULL OR (requested_effort_id IS NULL AND choices_command_id IS NULL))
        AND (requested_model_id IS NULL OR requested_model_id <> '')
        AND (requested_effort_id IS NULL OR requested_effort_id <> '')
        AND (choices_command_id IS NULL OR choices_command_id <> '')
    ),
    CONSTRAINT agents_context CHECK (
        (context_window_tokens IS NULL) = (context_used_tokens IS NULL)
        AND (context_window_tokens IS NULL) = (context_observed_at IS NULL)
        AND (context_window_tokens IS NULL) = (context_event_number IS NULL)
        AND (context_window_tokens IS NULL OR context_window_tokens BETWEEN 1 AND 10000000)
        AND (context_used_tokens IS NULL OR context_used_tokens BETWEEN 0 AND 10000000)
        AND (context_event_number IS NULL OR context_event_number > 0)
    ),
    CONSTRAINT agents_active_user_turn
    FOREIGN KEY (id, active_turn) REFERENCES thread_items (agent_id, user_turn)
    DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT agents_stalled_turn CHECK (
        stalled_turn IS NULL OR stalled_turn BETWEEN 1 AND last_item_number
    ),
    CONSTRAINT agents_run_mode_change_cause CHECK ((run_mode_change = 3) = (run_mode_change_cause IS NOT NULL)),
    CONSTRAINT agents_handoff_release CHECK ((handoff_release_start IS NULL) = (handoff_release_by IS NULL)),
    CONSTRAINT agents_usage_hold CHECK ((usage_hold_account_id IS NULL) = (usage_hold_until IS NULL)),
    CONSTRAINT agents_terminal_dialog_whole CHECK (
        (terminal_dialog_text IS NULL) = (terminal_waiting_since IS NULL)
        AND (NOT terminal_dialog_shown OR terminal_dialog_text IS NOT NULL)),
    CONSTRAINT agents_level_waits CHECK (NOT level_waits OR requested_level IS NOT NULL),
    CONSTRAINT agents_sign_in CHECK (
        (sign_in_id IS NULL) = (sign_in_revision IS NULL)
        AND (sign_in_id IS NULL OR sign_in_id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')
        AND (sign_in_revision IS NULL OR sign_in_revision >= 0)
        AND (sign_in_renewal IS NULL OR sign_in_renewal IN ('waiting', 'stopping'))
    )
) STRICT;

CREATE TABLE thread_items (
    agent_id TEXT NOT NULL REFERENCES agents (id),
    number INT NOT NULL,
    turn INT NOT NULL,
    began_at TEXT NOT NULL,
    revision INT NOT NULL,
    kind TEXT NOT NULL,
    text TEXT,
    tool_title TEXT,
    tool_status INT,
    tool_revision INT,
    note_kind INT,
    note_subject TEXT,
    origin TEXT,
    origin_agent_id TEXT,
    delivery TEXT,
    start_id TEXT,
    tool_kind INT NOT NULL DEFAULT 0 CHECK (tool_kind BETWEEN 0 AND 9),
    tool_preview TEXT NOT NULL DEFAULT '' CHECK (octet_length(tool_preview) <= 2048),
    tool_output_bytes INT NOT NULL DEFAULT 0 CHECK (tool_output_bytes BETWEEN 0 AND 1048576),
    tool_output_cut INT NOT NULL DEFAULT false CHECK (tool_output_cut IN (0, 1)),
    request_id TEXT,
    message_references TEXT NOT NULL DEFAULT '[]' CHECK (json_type(message_references) = 'array'),
    post_id TEXT,
    user_turn INT
    GENERATED ALWAYS AS (CASE WHEN (kind = 'user' OR (kind = 'note' AND note_kind = 26)) AND turn = number THEN turn END) STORED,
    terminal_turn_id TEXT
    CHECK (terminal_turn_id IS NULL OR (kind = 'user' AND number = turn AND origin = 'owner')),
    steps_phase TEXT,
    steps TEXT,
    answered_request_id TEXT,
    PRIMARY KEY (agent_id, number),
    CONSTRAINT thread_items_counters CHECK (
        number > 0 AND turn BETWEEN 1 AND number AND revision > 0
        AND (tool_revision IS NULL OR tool_revision > 0)
    ),
    CONSTRAINT thread_items_message CHECK (
        (kind = 'user' OR (origin IS NULL AND origin_agent_id IS NULL AND delivery IS NULL AND start_id IS NULL))
        AND (origin IS NULL OR origin IN ('owner', 'lgtm_studio', 'agent', 'notice'))
        AND (delivery IS NULL OR delivery IN ('sent', 'steered', 'began_turn', 'not_delivered'))
        AND (coalesce(origin IN ('agent', 'notice'), false) = (origin_agent_id IS NOT NULL))
    ),
    CONSTRAINT thread_items_content CHECK (
        (kind IN ('user', 'agent') AND text IS NOT NULL
            AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
            AND note_kind IS NULL AND note_subject IS NULL AND request_id IS NULL)
        OR (kind = 'tools' AND text IS NULL
            AND tool_title IS NOT NULL AND tool_status IS NOT NULL AND tool_revision IS NOT NULL
            AND note_kind IS NULL AND note_subject IS NULL AND request_id IS NULL)
        OR (kind = 'note' AND text IS NULL
            AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
            AND note_kind IS NOT NULL AND request_id IS NULL)
        OR (kind = 'request' AND text IS NULL
            AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
            AND note_kind IS NULL AND note_subject IS NULL
            AND request_id IS NOT NULL AND request_id <> '')
    ),
    CONSTRAINT thread_items_user_turn UNIQUE (agent_id, user_turn),
    CONSTRAINT thread_items_steps CHECK ((steps_phase IS NULL) = (steps IS NULL)),
    CONSTRAINT thread_item_answer CHECK (answered_request_id IS NULL OR
        (answered_request_id <> '' AND kind = 'user' AND origin IS NOT DISTINCT FROM 'owner' AND post_id IS NULL))
) STRICT;

CREATE TABLE thread_output_items (
    agent_id TEXT NOT NULL REFERENCES agents (id),
    item_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    turn INT NOT NULL,
    kind TEXT NOT NULL,
    item_number INT NOT NULL,
    began_at TEXT NOT NULL,
    output_gap INT NOT NULL DEFAULT false CHECK (output_gap IN (0, 1)),
    PRIMARY KEY (agent_id, item_id),
    CONSTRAINT thread_output_items_number UNIQUE (agent_id, item_number),
    CONSTRAINT thread_output_items_kind CHECK (kind IN ('agent', 'tools', 'note')),
    CONSTRAINT thread_output_items_counters CHECK (
        turn > 0 AND (item_number > turn OR (kind = 'note' AND item_number = turn))
    )
) STRICT;

CREATE TABLE harness_choices (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    present INT NOT NULL CHECK (present IN (0, 1)),
    describe_command_id TEXT,
    result BLOB,
    sign_in_id TEXT,
    UNIQUE (machine_id, harness),
    CONSTRAINT harness_choices_result CHECK (present OR result IS NULL)
) STRICT;

CREATE TABLE agent_stop_intents (
    machine_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    owner_requested_by TEXT,
    requested_at TEXT NOT NULL,
    unknown_start INT NOT NULL CHECK (unknown_start IN (0, 1)),
    command_id TEXT,
    PRIMARY KEY (machine_id, agent_id, start_id)
) STRICT;

CREATE TABLE agent_deferred_settlements (
    machine_id TEXT NOT NULL,
    command_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    turn INT,
    kind TEXT NOT NULL,
    outcome TEXT NOT NULL,
    PRIMARY KEY (machine_id, command_id),
    CONSTRAINT agent_deferred_settlements_turn CHECK (
        (kind = 'start_agent' AND turn IS NULL)
        OR (kind IN ('prompt', 'cancel_turn', 'steer') AND turn IS NOT NULL AND turn > 0)
    )
) STRICT;

CREATE TABLE agent_waiting_messages (
    agent_id TEXT NOT NULL,
    item INT NOT NULL,
    start_id TEXT NOT NULL,
    dispatched INT NOT NULL DEFAULT false CHECK (dispatched IN (0, 1)),
    usage_held INT NOT NULL DEFAULT false CHECK (usage_held IN (0, 1)),
    sends INT NOT NULL DEFAULT 0,
    PRIMARY KEY (agent_id, item),
    FOREIGN KEY (agent_id, item) REFERENCES thread_items (agent_id, number)
) STRICT;

CREATE TABLE thread_tool_outputs (
    agent_id TEXT NOT NULL,
    item_number INT NOT NULL,
    output TEXT NOT NULL CHECK (octet_length(output) BETWEEN 1 AND 1048576),
    PRIMARY KEY (agent_id, item_number),
    FOREIGN KEY (agent_id, item_number) REFERENCES thread_items (agent_id, number) ON DELETE CASCADE
) STRICT;

CREATE TABLE agent_waiting_notices (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    machine_id TEXT NOT NULL,
    lead_id TEXT NOT NULL REFERENCES agents (id),
    worker_id TEXT REFERENCES agents (id),
    text TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    origin TEXT NOT NULL DEFAULT 'notice',
    post_id TEXT,
    answered_request_id TEXT,
    CONSTRAINT agent_waiting_notices_origin CHECK (
        origin IN ('owner', 'lgtm_studio', 'agent', 'notice')
        AND (origin IN ('agent', 'notice')) = (worker_id IS NOT NULL)
    ),
    CONSTRAINT agent_waiting_notices_post CHECK (
        post_id IS NULL OR (post_id <> '' AND origin IN ('owner', 'agent'))
    ),
    CONSTRAINT agent_waiting_notices_text CHECK (octet_length(text) BETWEEN 1 AND 32896),
    CONSTRAINT agent_waiting_answer CHECK (answered_request_id IS NULL OR
        (answered_request_id <> '' AND origin = 'owner' AND post_id IS NULL))
) STRICT;

CREATE TABLE usage_sign_in_accounts (
    sign_in_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    account_id TEXT NOT NULL CHECK (account_id REGEXP '^[0-9a-f]{64}$'),
    PRIMARY KEY (sign_in_id, machine_id)
) STRICT;

CREATE TABLE agent_stalls (
    agent_id TEXT NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    turn INT NOT NULL,
    task_id TEXT,
    noticed_at TEXT NOT NULL,
    woken_at TEXT,
    told_at TEXT,
    told_owner INT NOT NULL DEFAULT false CHECK (told_owner IN (0, 1)),
    replaced INT NOT NULL DEFAULT false CHECK (replaced IN (0, 1)),
    PRIMARY KEY (agent_id, turn),
    CONSTRAINT agent_stalls_fields CHECK (turn > 0 AND (NOT told_owner OR told_at IS NOT NULL))
) STRICT;

CREATE TABLE task_assignment_stalls (
    task_id TEXT NOT NULL,
    event_number INT NOT NULL,
    told_at TEXT NOT NULL,
    PRIMARY KEY (task_id, event_number)
) STRICT;

CREATE TABLE agent_usage_waits (
    agent_id TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    turn INT NOT NULL,
    tries INT NOT NULL,
    given_up INT NOT NULL DEFAULT false CHECK (given_up IN (0, 1)),
    at TEXT NOT NULL,
    CONSTRAINT agent_usage_waits_fields CHECK (turn > 0 AND tries >= 0)
) STRICT;

CREATE TABLE agent_crash_restarts (
    agent_id TEXT NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    failed_start_id TEXT NOT NULL,
    at TEXT NOT NULL,
    resumed_start_id TEXT,
    PRIMARY KEY (agent_id, failed_start_id)
) STRICT;

CREATE TABLE team_idle_closes (
    team_lead_id TEXT NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    start_id TEXT NOT NULL,
    closed_at TEXT NOT NULL,
    PRIMARY KEY (team_lead_id, start_id)
) STRICT;

CREATE TABLE lead_wait_notices (
    lead_id TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    told_at TEXT NOT NULL
) STRICT;

CREATE TABLE native_session_backups (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    sign_in_id TEXT NOT NULL,
    filename TEXT NOT NULL,
    digest BLOB NOT NULL CHECK (octet_length(digest) = 32),
    ciphertext BLOB NOT NULL,
    saved_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE native_session_heads (
    agent_id TEXT PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    backup_id TEXT NOT NULL REFERENCES native_session_backups(id) ON DELETE CASCADE
) STRICT;

CREATE TABLE native_session_restores (
    agent_id TEXT PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    backup_id TEXT NOT NULL REFERENCES native_session_backups(id) ON DELETE CASCADE
) STRICT;

CREATE UNIQUE INDEX agents_bound_start ON agents (start_id) WHERE start_id IS NOT NULL;

CREATE INDEX agents_machine ON agents (machine_id);

CREATE INDEX agents_starting_deadline ON agents (created_at, id) WHERE state = 'starting';

CREATE INDEX agent_waiting_messages_start ON agent_waiting_messages (agent_id, start_id, item);

CREATE UNIQUE INDEX agents_project_lead ON agents (project_id) WHERE role = 'lead';

CREATE UNIQUE INDEX agents_project_name ON agents (project_id, name);

CREATE INDEX agents_started_by ON agents (started_by_agent_id, id) WHERE started_by_agent_id IS NOT NULL;

CREATE INDEX agent_waiting_notices_lead ON agent_waiting_notices (lead_id, id);

CREATE INDEX agent_waiting_notices_machine ON agent_waiting_notices (machine_id, id);

CREATE UNIQUE INDEX thread_items_request ON thread_items (agent_id, request_id) WHERE request_id IS NOT NULL;

CREATE INDEX agents_sign_in ON agents (sign_in_id) WHERE sign_in_id IS NOT NULL;

CREATE INDEX usage_sign_in_accounts_machine ON usage_sign_in_accounts (machine_id);

CREATE INDEX agent_crash_restarts_resumed ON agent_crash_restarts (agent_id, at) WHERE resumed_start_id IS NOT NULL;

CREATE UNIQUE INDEX thread_items_terminal_turn
    ON thread_items (agent_id, start_id, terminal_turn_id)
    WHERE terminal_turn_id IS NOT NULL;

CREATE INDEX native_session_restores_backup ON native_session_restores(backup_id);

CREATE TRIGGER agents_store_requested_choices AFTER UPDATE OF state ON agents
WHEN NEW.state IN ('failed', 'stopped') AND NEW.requested_model_id IS NOT NULL
BEGIN
    UPDATE agents SET model_id = NEW.requested_model_id,
        effort_id = NEW.requested_effort_id,
        requested_model_id = NULL, requested_effort_id = NULL, choices_command_id = NULL
    WHERE id = NEW.id;
END;

-- The role checks change when the agent roles change. Keep them in one
-- replaceable view so a new rule does not rebuild the referenced table.
CREATE VIEW invalid_agent_roles AS
SELECT id FROM agents WHERE NOT (
    role IN ('lead', 'team_lead', 'builder', 'test_writer', 'reviewer')
    AND (role = 'lead' OR started_by_agent_id IS NOT NULL)
    AND (role = 'lead') = (task IS NULL)
    AND (worktree_path IS NULL OR branch IS NOT NULL)
    AND (branch IS NULL OR octet_length(branch) BETWEEN 1 AND 255)
    AND (worktree_path IS NULL OR octet_length(worktree_path) BETWEEN 1 AND 8192)
    AND (last_answer_turn IS NULL OR last_answer_turn BETWEEN 1 AND last_item_number)
);

CREATE TRIGGER agents_check_role_insert AFTER INSERT ON agents
WHEN EXISTS (SELECT 1 FROM invalid_agent_roles WHERE id = NEW.id)
BEGIN
    SELECT RAISE(ABORT, 'agents_role');
END;

CREATE TRIGGER agents_check_role_update AFTER UPDATE ON agents
WHEN EXISTS (SELECT 1 FROM invalid_agent_roles WHERE id = NEW.id)
BEGIN
    SELECT RAISE(ABORT, 'agents_role');
END;

-- Until the resumed message migration, the active turn also bounds the start.
CREATE TRIGGER agents_start_turn_insert BEFORE INSERT ON agents
WHEN NEW.start_turn > NEW.last_turn
BEGIN
    SELECT RAISE(ABORT, 'agents_start_turn_check');
END;
CREATE TRIGGER agents_start_turn_update BEFORE UPDATE ON agents
WHEN NEW.start_turn > NEW.last_turn
BEGIN
    SELECT RAISE(ABORT, 'agents_start_turn_check');
END;
