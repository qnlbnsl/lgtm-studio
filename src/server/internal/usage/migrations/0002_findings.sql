-- Usage findings and the review guardrails that the owner applied from them. Stage 1, part 4.
-- The first finding is a review step of one sprint whose automated review rounds reached three.

-- A usage finding. One review series, the plan review or the product review of one sprint, has at
-- most one finding. A later round updates its evidence, and never its state.
CREATE TABLE usage_findings (
    id text PRIMARY KEY,
    series_id text NOT NULL UNIQUE,
    repository_id text NOT NULL,
    project_id text NOT NULL,
    -- The workflow stage of the measured turns, or empty for turns outside a known stage.
    stage_key text NOT NULL DEFAULT '',
    -- The review step that the guardrail names, such as plan_review.
    workflow_step_key text NOT NULL CHECK (octet_length(workflow_step_key) BETWEEN 1 AND 64),
    title text NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 256),
    cause text NOT NULL CHECK (octet_length(cause) BETWEEN 1 AND 1024),
    completed_review_rounds integer NOT NULL CHECK (completed_review_rounds > 0),
    -- The automated review rounds that the proposed guardrail allows before the lead decides.
    proposed_max_rounds integer NOT NULL CHECK (proposed_max_rounds > 0),
    -- The half-open interval of the evidence.
    from_at timestamptz NOT NULL,
    until_at timestamptz NOT NULL,
    -- The UsageFindingState of the contract: 1 open, 2 dismissed, 3 applied.
    state smallint NOT NULL CHECK (state BETWEEN 1 AND 3),
    -- The UsageGuardrailScope of the newest application, or NULL before one.
    applied_scope smallint CHECK (applied_scope BETWEEN 1 AND 2),
    recorded_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    CHECK (from_at < until_at)
);
CREATE INDEX usage_findings_list ON usage_findings ((state <> 1), recorded_at DESC, id DESC);

-- The turns that a finding measured. A drill-down from the finding counts exactly these turns.
CREATE TABLE usage_finding_turns (
    finding_id text NOT NULL REFERENCES usage_findings (id) ON DELETE CASCADE,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    turn bigint NOT NULL,
    PRIMARY KEY (finding_id, agent_id, start_id, turn)
);

-- The review rules of the workflow's policy that the owner applied from a finding. A rule of one
-- repository wins over the rule of all repositories, whose repository_id is empty.
CREATE TABLE usage_review_guardrails (
    repository_id text NOT NULL,
    workflow_step_key text NOT NULL CHECK (octet_length(workflow_step_key) BETWEEN 1 AND 64),
    max_automated_review_rounds integer NOT NULL CHECK (max_automated_review_rounds > 0),
    -- The finding whose application installed the rule.
    finding_id text NOT NULL,
    applied_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (repository_id, workflow_step_key)
);
