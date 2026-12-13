CREATE TABLE usage_accounts (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    account_id TEXT NOT NULL DEFAULT '' CHECK (account_id = '' OR account_id REGEXP '^[0-9a-f]{64}$'),
    signed_in INT NOT NULL CHECK (signed_in IN (0, 1)),
    observed_at TEXT,
    ordinary_usage_allowed INT CHECK (ordinary_usage_allowed IN (0, 1)),
    denied INT NOT NULL DEFAULT false CHECK (denied IN (0, 1)),
    observation_revision INT NOT NULL DEFAULT 0,
    ordinary_restriction_cleared INT NOT NULL DEFAULT false CHECK (ordinary_restriction_cleared IN (0, 1)),
    UNIQUE (machine_id, harness)
) STRICT;

CREATE TABLE usage_limits (
    account_row TEXT NOT NULL REFERENCES usage_accounts (id) ON DELETE CASCADE,
    key TEXT NOT NULL CHECK (octet_length(key) BETWEEN 1 AND 64),
    model_id TEXT NOT NULL DEFAULT '' CHECK (octet_length(model_id) <= 128),
    window_minutes INT CHECK (window_minutes >= 0),
    used_basis_points INT CHECK (used_basis_points BETWEEN 0 AND 10000),
    observed_at TEXT NOT NULL,
    resets_at TEXT,
    signal INT NOT NULL CHECK (signal BETWEEN 0 AND 3),
    restriction_cleared INT NOT NULL DEFAULT false CHECK (restriction_cleared IN (0, 1)),
    PRIMARY KEY (account_row, key, model_id)
) STRICT;

CREATE TABLE usage_starts (
    start_id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    account_id TEXT NOT NULL DEFAULT '' CHECK (account_id = '' OR account_id REGEXP '^[0-9a-f]{64}$'),
    bound_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE usage_turns (
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    turn INT NOT NULL CHECK (turn > 0),
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    machine_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    project_id TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    account_id TEXT NOT NULL DEFAULT '',
    account_key TEXT NOT NULL,
    stage_key TEXT NOT NULL DEFAULT '',
    recorded_at TEXT NOT NULL,
    price_version TEXT NOT NULL,
    has_counts INT NOT NULL CHECK (has_counts IN (0, 1)),
    tokens INT NOT NULL CHECK (tokens >= 0),
    priced_tokens INT NOT NULL CHECK (priced_tokens BETWEEN 0 AND tokens),
    cost_pico_usd TEXT CHECK (cost_pico_usd REGEXP '^[0-9]+$'),
    UNIQUE (agent_id, start_id, turn)
) STRICT;

CREATE TABLE usage_turn_models (
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    turn INT NOT NULL,
    model_id TEXT NOT NULL CHECK (octet_length(model_id) <= 128),
    input_tokens INT CHECK (input_tokens >= 0),
    cache_read_tokens INT CHECK (cache_read_tokens >= 0),
    cache_write_tokens INT CHECK (cache_write_tokens >= 0),
    output_tokens INT CHECK (output_tokens >= 0),
    tokens INT NOT NULL CHECK (tokens >= 0),
    priced INT NOT NULL CHECK (priced IN (0, 1)),
    cost_pico_usd TEXT CHECK (cost_pico_usd REGEXP '^[0-9]+$'),
    PRIMARY KEY (agent_id, start_id, turn, model_id),
    FOREIGN KEY (agent_id, start_id, turn) REFERENCES usage_turns (agent_id, start_id, turn) ON DELETE CASCADE
) STRICT;

CREATE TABLE usage_findings (
    id TEXT PRIMARY KEY,
    series_id TEXT NOT NULL UNIQUE,
    repository_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    stage_key TEXT NOT NULL DEFAULT '',
    workflow_step_key TEXT NOT NULL CHECK (octet_length(workflow_step_key) BETWEEN 1 AND 64),
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 256),
    cause TEXT NOT NULL CHECK (octet_length(cause) BETWEEN 1 AND 1024),
    completed_review_rounds INT NOT NULL CHECK (completed_review_rounds > 0),
    proposed_max_rounds INT NOT NULL CHECK (proposed_max_rounds > 0),
    from_at TEXT NOT NULL,
    until_at TEXT NOT NULL,
    state INT NOT NULL CHECK (state BETWEEN 1 AND 3),
    applied_scope INT CHECK (applied_scope BETWEEN 1 AND 2),
    recorded_at TEXT NOT NULL DEFAULT (lgtm_now()),
    CHECK (from_at < until_at)
) STRICT;

CREATE TABLE usage_finding_turns (
    finding_id TEXT NOT NULL REFERENCES usage_findings (id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    turn INT NOT NULL,
    PRIMARY KEY (finding_id, agent_id, start_id, turn)
) STRICT;

CREATE TABLE usage_review_guardrails (
    repository_id TEXT NOT NULL,
    workflow_step_key TEXT NOT NULL CHECK (octet_length(workflow_step_key) BETWEEN 1 AND 64),
    max_automated_review_rounds INT NOT NULL CHECK (max_automated_review_rounds > 0),
    finding_id TEXT NOT NULL,
    applied_at TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY (repository_id, workflow_step_key)
) STRICT;

CREATE TABLE usage_open_turns (
    agent_id TEXT PRIMARY KEY,
    start_id TEXT NOT NULL,
    turn INT NOT NULL CHECK (turn > 0),
    stage_key TEXT NOT NULL CHECK (octet_length(stage_key) <= 64)
) STRICT;

CREATE INDEX usage_starts_agent ON usage_starts (agent_id, bound_at DESC);

CREATE INDEX usage_turns_recorded ON usage_turns (recorded_at);

CREATE INDEX usage_findings_list ON usage_findings ((state <> 1), recorded_at DESC, id DESC);

-- Online observations advance even for repeated refusals or a new account
-- returning to the same slot.
CREATE TABLE usage_observation_revision (
    singleton INT PRIMARY KEY CHECK (singleton = 1),
    revision INT NOT NULL
) STRICT;

INSERT INTO usage_observation_revision VALUES (1, 0);

CREATE TRIGGER usage_observation_created AFTER INSERT ON usage_accounts
BEGIN
    UPDATE usage_observation_revision SET revision = revision + 1;
    UPDATE usage_accounts SET observation_revision = (SELECT revision FROM usage_observation_revision)
        WHERE id = NEW.id;
END;

CREATE TRIGGER usage_observation_changed AFTER UPDATE ON usage_accounts
WHEN NEW.observation_revision = OLD.observation_revision
BEGIN
    UPDATE usage_observation_revision SET revision = revision + 1;
    UPDATE usage_accounts SET observation_revision = (SELECT revision FROM usage_observation_revision)
        WHERE id = NEW.id;
END;
