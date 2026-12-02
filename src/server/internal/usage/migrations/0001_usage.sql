-- The account of each harness on each machine, as the machine last described and read it. Stage 1
-- treats the active sign-in of one harness on one machine as one account. The row's identifier
-- names the machine and harness pair and stays while the pair exists.
CREATE TABLE usage_accounts (
    id text PRIMARY KEY,
    machine_id text NOT NULL,
    harness text NOT NULL,
    -- The opaque account identifier, or empty while the account's identity is unknown.
    account_id text NOT NULL DEFAULT '' CHECK (account_id = '' OR account_id ~ '^[0-9a-f]{64}$'),
    signed_in boolean NOT NULL,
    -- The machine's time of the newest accepted reading, bounded by the server's receipt time.
    observed_at timestamptz,
    -- The provider's own decision about ordinary usage. NULL when it did not say so.
    ordinary_usage_allowed boolean,
    -- An account-wide exhaustion at a turn end that no reported window explains. Only a complete
    -- reading that confirms availability clears it.
    denied boolean NOT NULL DEFAULT false,
    UNIQUE (machine_id, harness)
);

-- The windows of an account's limits. A complete reading replaces them, and a sparse reading
-- changes only the windows that it names.
CREATE TABLE usage_limits (
    account_row text NOT NULL REFERENCES usage_accounts (id) ON DELETE CASCADE,
    key text NOT NULL CHECK (octet_length(key) BETWEEN 1 AND 64),
    -- The model of a model-specific bucket, or empty for a bucket of the whole account.
    model_id text NOT NULL DEFAULT '' CHECK (octet_length(model_id) <= 128),
    window_minutes integer CHECK (window_minutes >= 0),
    used_basis_points integer CHECK (used_basis_points BETWEEN 0 AND 10000),
    observed_at timestamptz NOT NULL,
    resets_at timestamptz,
    -- The provider's signal, numbered as the link's LimitSignal.
    signal smallint NOT NULL CHECK (signal BETWEEN 0 AND 3),
    PRIMARY KEY (account_row, key, model_id)
);

-- The account that each agent start was bound to when the server sent it. A resume keeps the
-- binding of the agent's latest start. History keeps the binding after the machine is removed.
CREATE TABLE usage_starts (
    start_id text PRIMARY KEY,
    agent_id text NOT NULL,
    machine_id text NOT NULL,
    harness text NOT NULL,
    account_id text NOT NULL DEFAULT '' CHECK (account_id = '' OR account_id ~ '^[0-9a-f]{64}$'),
    bound_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX usage_starts_agent ON usage_starts (agent_id, bound_at DESC);

-- The tokens of each accepted turn, recorded once by agent, start and turn. The sequence orders
-- ingestion, so that a page of a breakdown can name the cutoff it was read at.
CREATE TABLE usage_turns (
    agent_id text NOT NULL,
    start_id text NOT NULL,
    turn bigint NOT NULL CHECK (turn > 0),
    seq bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    machine_id text NOT NULL,
    harness text NOT NULL,
    project_id text NOT NULL,
    repository_id text NOT NULL,
    account_id text NOT NULL DEFAULT '',
    -- The account dimension's key: the account identifier, or the machine and harness pair when
    -- the account's identity was unknown.
    account_key text NOT NULL,
    -- The workflow stage when the turn began, or empty for a turn outside a known stage.
    stage_key text NOT NULL DEFAULT '',
    recorded_at timestamptz NOT NULL,
    price_version text NOT NULL,
    -- False when the harness reported no token counts for the turn.
    has_counts boolean NOT NULL,
    tokens bigint NOT NULL CHECK (tokens >= 0),
    priced_tokens bigint NOT NULL CHECK (priced_tokens BETWEEN 0 AND tokens),
    -- The estimated price in millionths of a millionth of a United States dollar. NULL when no
    -- token of the turn is priced.
    cost_pico_usd numeric CHECK (cost_pico_usd >= 0),
    PRIMARY KEY (agent_id, start_id, turn)
);
CREATE INDEX usage_turns_recorded ON usage_turns (recorded_at);

-- The tokens of one model in one turn, as the harness reported them, in disjoint categories.
CREATE TABLE usage_turn_models (
    agent_id text NOT NULL,
    start_id text NOT NULL,
    turn bigint NOT NULL,
    -- The model, or empty when the harness gave no model breakdown.
    model_id text NOT NULL CHECK (octet_length(model_id) <= 128),
    input_tokens bigint CHECK (input_tokens >= 0),
    cache_read_tokens bigint CHECK (cache_read_tokens >= 0),
    cache_write_tokens bigint CHECK (cache_write_tokens >= 0),
    output_tokens bigint CHECK (output_tokens >= 0),
    tokens bigint NOT NULL CHECK (tokens >= 0),
    priced boolean NOT NULL,
    cost_pico_usd numeric CHECK (cost_pico_usd >= 0),
    PRIMARY KEY (agent_id, start_id, turn, model_id),
    FOREIGN KEY (agent_id, start_id, turn) REFERENCES usage_turns (agent_id, start_id, turn) ON DELETE CASCADE
);
