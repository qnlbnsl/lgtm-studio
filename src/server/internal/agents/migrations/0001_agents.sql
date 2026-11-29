CREATE TABLE agents (
    id text PRIMARY KEY,
    project_id text NOT NULL UNIQUE,
    machine_id text NOT NULL,
    name text NOT NULL,
    harness text NOT NULL,
    model_id text CHECK (model_id <> ''),
    effort_id text CHECK (effort_id <> ''),
    permission_level integer NOT NULL,
    state text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    start_id text CHECK (start_id <> ''),
    run_id text,
    session_id text,
    mode_id text,
    active_turn bigint,
    last_turn bigint NOT NULL,
    holds_folder boolean NOT NULL,
    failure_reason text,
    failure_before_start boolean NOT NULL DEFAULT false,
    started_at timestamptz,
    last_output_at timestamptz,
    last_item_number bigint NOT NULL,
    thread_revision bigint NOT NULL,
    state_thread_revision bigint NOT NULL,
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
        AND thread_revision >= 0
        AND state_thread_revision BETWEEN 0 AND thread_revision
    )
);

CREATE UNIQUE INDEX agents_bound_start ON agents (start_id) WHERE start_id IS NOT NULL;
CREATE INDEX agents_machine ON agents (machine_id);
CREATE INDEX agents_starting_deadline ON agents (created_at, id) WHERE state = 'starting';

CREATE TABLE thread_items (
    agent_id text NOT NULL REFERENCES agents (id),
    number bigint NOT NULL,
    turn bigint NOT NULL,
    began_at timestamptz NOT NULL,
    revision bigint NOT NULL,
    kind text NOT NULL,
    text text,
    tool_title text,
    tool_status integer,
    tool_revision bigint,
    note_kind integer,
    note_subject text,
    user_turn bigint GENERATED ALWAYS AS (CASE WHEN kind = 'user' THEN turn END) STORED,
    PRIMARY KEY (agent_id, number),
    CONSTRAINT thread_items_user_turn UNIQUE (agent_id, user_turn),
    CONSTRAINT thread_items_counters CHECK (
        number > 0 AND turn BETWEEN 1 AND number AND revision > 0
        AND (tool_revision IS NULL OR tool_revision > 0)
    ),
    CONSTRAINT thread_items_user_number CHECK (kind <> 'user' OR number = turn),
    CONSTRAINT thread_items_content CHECK (
        (kind IN ('user', 'agent') AND text IS NOT NULL
            AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
            AND note_kind IS NULL AND note_subject IS NULL)
        OR (kind = 'tools' AND text IS NULL
            AND tool_title IS NOT NULL AND tool_status IS NOT NULL AND tool_revision IS NOT NULL
            AND note_kind IS NULL AND note_subject IS NULL)
        OR (kind = 'note' AND text IS NULL
            AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
            AND note_kind IS NOT NULL)
    )
);

-- The generated user turn makes this reference match only an item that opened the turn.
ALTER TABLE agents ADD CONSTRAINT agents_active_user_turn
    FOREIGN KEY (id, active_turn) REFERENCES thread_items (agent_id, user_turn)
    DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE thread_output_items (
    agent_id text NOT NULL REFERENCES agents (id),
    item_id text NOT NULL,
    start_id text NOT NULL,
    run_id text NOT NULL,
    turn bigint NOT NULL,
    kind text NOT NULL,
    item_number bigint NOT NULL,
    began_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, item_id),
    CONSTRAINT thread_output_items_number UNIQUE (agent_id, item_number),
    CONSTRAINT thread_output_items_counters CHECK (turn > 0 AND item_number > turn),
    CONSTRAINT thread_output_items_kind CHECK (kind IN ('agent', 'tools', 'note'))
);

CREATE TABLE harness_choices (
    id text PRIMARY KEY,
    machine_id text NOT NULL,
    harness text NOT NULL,
    present boolean NOT NULL,
    describe_command_id text,
    result bytea,
    UNIQUE (machine_id, harness),
    CONSTRAINT harness_choices_result CHECK (present OR result IS NULL)
);

CREATE TABLE agent_stop_intents (
    machine_id text NOT NULL,
    start_id text NOT NULL,
    agent_id text NOT NULL,
    owner_requested_by text,
    requested_at timestamptz NOT NULL,
    unknown_start boolean NOT NULL,
    command_id text,
    PRIMARY KEY (machine_id, agent_id, start_id)
);

CREATE TABLE agent_deferred_settlements (
    machine_id text NOT NULL,
    command_id text NOT NULL,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    turn bigint,
    kind text NOT NULL,
    outcome text NOT NULL,
    PRIMARY KEY (machine_id, command_id),
    CONSTRAINT agent_deferred_settlements_turn CHECK (
        (kind = 'start_agent' AND turn IS NULL)
        OR (kind IN ('prompt', 'cancel_turn') AND turn IS NOT NULL AND turn > 0)
    )
);
