-- Stage 2, part 11: the test runs that the server spreads over the machines with the role "Tests".

-- The definition that the owner approved for a repository. A run uses it, never the file of its
-- source as it is.
CREATE TABLE test_definitions (
    repository_id text PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    definition text NOT NULL CHECK (octet_length(definition) BETWEEN 1 AND 16384),
    sha256 bytea NOT NULL CHECK (octet_length(sha256) = 32),
    approved_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- A source file is proposed once per digest. A later As you go addition can reproduce an
-- earlier approval after the owner removed a suite. Keep each decision and one open review.
CREATE TABLE test_proposals (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    definition text NOT NULL CHECK (octet_length(definition) <= 16384),
    sha256 bytea NOT NULL CHECK (octet_length(sha256) = 32),
    error text CHECK (error <> ''),
    seen_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    run_id text NOT NULL DEFAULT '',
    decision text CHECK (decision IN ('approved', 'rejected')),
    decided_at timestamptz,
    CONSTRAINT test_proposals_decided_together CHECK ((decision IS NULL) = (decided_at IS NULL)),
    CONSTRAINT test_proposals_error_rejected CHECK (error IS NULL OR decision IS DISTINCT FROM 'approved')
);
CREATE UNIQUE INDEX test_proposals_pending ON test_proposals (repository_id, sha256) WHERE decision IS NULL;
CREATE INDEX test_proposals_history ON test_proposals (repository_id, sha256) WHERE decision IS NOT NULL;
CREATE INDEX test_proposals_open ON test_proposals (repository_id, seen_at) WHERE decision IS NULL;

-- The budgets of each suite, which only an owner session sets. A suite without a row has a test
-- budget of 20 seconds and no suite budget.
CREATE TABLE test_budgets (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    suite_key text NOT NULL CHECK (suite_key ~ '^[a-z][a-z0-9-]{0,31}$'),
    suite_budget_seconds integer CHECK (suite_budget_seconds BETWEEN 1 AND 86400),
    test_budget_seconds integer NOT NULL DEFAULT 20 CHECK (test_budget_seconds BETWEEN 1 AND 3600),
    proposed_suite_budget_seconds integer CHECK (proposed_suite_budget_seconds BETWEEN 1 AND 86400),
    proposed_from_run_id text,
    CONSTRAINT test_budgets_proposal_together CHECK ((proposed_suite_budget_seconds IS NULL) = (proposed_from_run_id IS NULL)),
    PRIMARY KEY (repository_id, suite_key)
);
CREATE TABLE test_budget_items (
    repository_id text NOT NULL,
    suite_key text NOT NULL,
    item text NOT NULL CHECK (octet_length(item) BETWEEN 1 AND 1024),
    budget_seconds integer NOT NULL CHECK (budget_seconds BETWEEN 1 AND 3600),
    PRIMARY KEY (repository_id, suite_key, item),
    FOREIGN KEY (repository_id, suite_key) REFERENCES test_budgets (repository_id, suite_key) ON DELETE CASCADE
);

-- A packed source, by the identifier of its Git tree. Its data lives in chunks of 1 MiB, written
-- under the upload that stored it. A chunk without a stored source belongs to an upload that has
-- not ended or that failed, and the sweep removes it.
CREATE TABLE test_sources (
    tree_id text PRIMARY KEY CHECK (tree_id ~ '^([0-9a-f]{40}|[0-9a-f]{64})$'),
    upload_id text NOT NULL UNIQUE,
    size_bytes bigint NOT NULL CHECK (size_bytes BETWEEN 1 AND 268435456),
    sha256 bytea NOT NULL CHECK (octet_length(sha256) = 32),
    stored_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    used_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE test_source_chunks (
    upload_id text NOT NULL,
    number integer NOT NULL CHECK (number >= 0),
    data bytea NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 1048576),
    written_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (upload_id, number)
);
-- The starts of agents that sent or asked for a tree, which may name it in run_tests.
CREATE TABLE test_source_holders (
    tree_id text NOT NULL REFERENCES test_sources (tree_id) ON DELETE CASCADE,
    agent_id text NOT NULL,
    start_id text NOT NULL,
    PRIMARY KEY (tree_id, agent_id, start_id)
);

-- A run of the tests of one source.
CREATE TABLE test_runs (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    project_id text,
    agent_id text,
    agent_machine_id text,
    class text NOT NULL CHECK (class IN ('check', 'full')),
    scope integer NOT NULL CHECK (scope IN (1, 2)),
    commit text,
    tree_id text NOT NULL,
    with_changes boolean NOT NULL,
    source_bytes bigint NOT NULL,
    source_sha256 bytea NOT NULL,
    definition text NOT NULL,
    definition_sha256 bytea NOT NULL CHECK (octet_length(definition_sha256) = 32),
    definition_differs boolean NOT NULL,
    changed_paths_known boolean NOT NULL DEFAULT false,
    changed_paths text[] NOT NULL DEFAULT '{}',
    state text NOT NULL CHECK (state IN ('queued', 'running', 'passed', 'failed', 'over_budget', 'no_machine_fits', 'stopped', 'errored')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    finished_at timestamptz,
    notice_pending boolean NOT NULL DEFAULT false,
    -- bell is true while a failed run that the owner started is an entry of the bell (rule 63).
    bell boolean NOT NULL DEFAULT false,
    CONSTRAINT test_runs_agent_together CHECK ((agent_id IS NULL) = (agent_machine_id IS NULL)),
    CONSTRAINT test_runs_finished CHECK ((finished_at IS NULL) = (state IN ('queued', 'running')))
);
CREATE INDEX test_runs_repository ON test_runs (repository_id, created_at DESC);
CREATE INDEX test_runs_open ON test_runs (created_at) WHERE finished_at IS NULL;
CREATE INDEX test_runs_notices ON test_runs (id) WHERE notice_pending;
CREATE INDEX test_runs_bell ON test_runs (repository_id) WHERE bell;

-- A leg is one suite of a run on one operating system. unmet holds the needs that no runner met,
-- as pairs of a kind and a value.
CREATE TABLE test_legs (
    run_id text NOT NULL REFERENCES test_runs (id) ON DELETE CASCADE,
    suite_key text NOT NULL,
    os text NOT NULL CHECK (os IN ('linux', 'macos')),
    position integer NOT NULL,
    state text NOT NULL CHECK (state IN ('waiting', 'listing', 'running', 'passed', 'failed', 'over_budget', 'no_machine_fits', 'not_affected', 'stopped', 'errored')),
    unmet jsonb NOT NULL DEFAULT '[]',
    suite_budget_ms bigint,
    test_budget_ms integer NOT NULL,
    items integer NOT NULL DEFAULT 0,
    PRIMARY KEY (run_id, suite_key, os)
);

-- A job is what one runner does at a time: the list of a leg, or a part of its items. A part of the
-- lister names the lister's machine before it is sent.
CREATE TABLE test_jobs (
    id text PRIMARY KEY,
    run_id text NOT NULL,
    suite_key text NOT NULL,
    os text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('list', 'part')),
    machine_id text,
    list_job_id text,
    state text NOT NULL CHECK (state IN ('queued', 'sent', 'finished', 'errored', 'stopped')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    sent_at timestamptz,
    ended_at timestamptz,
    item_count integer NOT NULL DEFAULT 0,
    list_pages integer,
    fault text,
    prepare_ms integer,
    wall_ms bigint,
    output text,
    stop_requested boolean NOT NULL DEFAULT false,
    stop_sent boolean NOT NULL DEFAULT false,
    FOREIGN KEY (run_id, suite_key, os) REFERENCES test_legs (run_id, suite_key, os) ON DELETE CASCADE
);
CREATE INDEX test_jobs_queued ON test_jobs (created_at) WHERE state = 'queued';
CREATE INDEX test_jobs_machine ON test_jobs (machine_id) WHERE state = 'sent';
CREATE INDEX test_jobs_run ON test_jobs (run_id);

-- The pages and items that a lister reported.
CREATE TABLE test_list_pages (
    job_id text NOT NULL REFERENCES test_jobs (id) ON DELETE CASCADE,
    page integer NOT NULL,
    PRIMARY KEY (job_id, page)
);
CREATE TABLE test_listed_items (
    job_id text NOT NULL REFERENCES test_jobs (id) ON DELETE CASCADE,
    item text NOT NULL,
    PRIMARY KEY (job_id, item)
);

-- The result of each item of a run. A late or repeated result changes nothing.
CREATE TABLE test_results (
    run_id text NOT NULL REFERENCES test_runs (id) ON DELETE CASCADE,
    suite_key text NOT NULL,
    os text NOT NULL,
    item text NOT NULL,
    job_id text NOT NULL,
    machine_id text NOT NULL,
    outcome integer NOT NULL CHECK (outcome BETWEEN 1 AND 7),
    duration_ms integer NOT NULL CHECK (duration_ms >= 0),
    budget_ms integer NOT NULL,
    output text,
    PRIMARY KEY (run_id, suite_key, os, item)
);
CREATE INDEX test_results_duration ON test_results (run_id, duration_ms DESC);
