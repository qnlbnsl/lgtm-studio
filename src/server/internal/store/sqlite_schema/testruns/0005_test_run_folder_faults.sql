CREATE TABLE test_definitions (
    repository_id TEXT PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    definition TEXT NOT NULL CHECK (octet_length(definition) BETWEEN 1 AND 16384),
    sha256 BLOB NOT NULL CHECK (octet_length(sha256) = 32),
    approved_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE test_proposals (
    id TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    definition TEXT NOT NULL CHECK (octet_length(definition) <= 16384),
    sha256 BLOB NOT NULL CHECK (octet_length(sha256) = 32),
    error TEXT CHECK (error <> ''),
    seen_at TEXT NOT NULL DEFAULT (lgtm_now()),
    run_id TEXT NOT NULL DEFAULT '',
    decision TEXT CHECK (decision IN ('approved', 'rejected')),
    decided_at TEXT,
    CONSTRAINT test_proposals_decided_together CHECK ((decision IS NULL) = (decided_at IS NULL)),
    CONSTRAINT test_proposals_error_rejected CHECK (error IS NULL OR decision IS DISTINCT FROM 'approved')
) STRICT;
CREATE UNIQUE INDEX test_proposals_pending ON test_proposals (repository_id, sha256) WHERE decision IS NULL;
CREATE INDEX test_proposals_history ON test_proposals (repository_id, sha256) WHERE decision IS NOT NULL;

CREATE TABLE test_budgets (
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    suite_key TEXT NOT NULL CHECK (suite_key REGEXP '^[a-z][a-z0-9-]{0,31}$'),
    suite_budget_seconds INT CHECK (suite_budget_seconds BETWEEN 1 AND 86400),
    test_budget_seconds INT NOT NULL DEFAULT 20 CHECK (test_budget_seconds BETWEEN 1 AND 3600),
    proposed_suite_budget_seconds INT CHECK (proposed_suite_budget_seconds BETWEEN 1 AND 86400),
    proposed_from_run_id TEXT,
    CONSTRAINT test_budgets_proposal_together CHECK ((proposed_suite_budget_seconds IS NULL) = (proposed_from_run_id IS NULL)),
    PRIMARY KEY (repository_id, suite_key)
) STRICT;

CREATE TABLE test_budget_items (
    repository_id TEXT NOT NULL,
    suite_key TEXT NOT NULL,
    item TEXT NOT NULL CHECK (octet_length(item) BETWEEN 1 AND 1024),
    budget_seconds INT NOT NULL CHECK (budget_seconds BETWEEN 1 AND 3600),
    PRIMARY KEY (repository_id, suite_key, item),
    FOREIGN KEY (repository_id, suite_key) REFERENCES test_budgets (repository_id, suite_key) ON DELETE CASCADE
) STRICT;

CREATE TABLE test_sources (
    tree_id TEXT PRIMARY KEY CHECK (tree_id REGEXP '^([0-9a-f]{40}|[0-9a-f]{64})$'),
    upload_id TEXT NOT NULL UNIQUE,
    size_bytes INT NOT NULL CHECK (size_bytes BETWEEN 1 AND 268435456),
    sha256 BLOB NOT NULL CHECK (octet_length(sha256) = 32),
    stored_at TEXT NOT NULL DEFAULT (lgtm_now()),
    used_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE test_source_chunks (
    upload_id TEXT NOT NULL,
    number INT NOT NULL CHECK (number >= 0),
    data BLOB NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 1048576),
    written_at TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY (upload_id, number)
) STRICT;

CREATE TABLE test_source_holders (
    tree_id TEXT NOT NULL REFERENCES test_sources (tree_id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    PRIMARY KEY (tree_id, agent_id, start_id)
) STRICT;

-- New run classes can be added without rebuilding the parent of every leg.
CREATE TABLE test_run_classes (class TEXT PRIMARY KEY) STRICT;
INSERT INTO test_run_classes VALUES ('check'), ('full');

CREATE TABLE test_runs (
    id TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    project_id TEXT,
    agent_id TEXT,
    agent_machine_id TEXT,
    class TEXT NOT NULL REFERENCES test_run_classes(class),
    scope INT NOT NULL CHECK (scope IN (1, 2)),
    "commit" TEXT,
    tree_id TEXT NOT NULL,
    with_changes INT NOT NULL CHECK (with_changes IN (0, 1)),
    source_bytes INT NOT NULL,
    source_sha256 BLOB NOT NULL,
    definition TEXT NOT NULL,
    definition_sha256 BLOB NOT NULL CHECK (octet_length(definition_sha256) = 32),
    definition_differs INT NOT NULL CHECK (definition_differs IN (0, 1)),
    changed_paths_known INT NOT NULL DEFAULT false CHECK (changed_paths_known IN (0, 1)),
    changed_paths TEXT NOT NULL DEFAULT '[]' CHECK (json_type(changed_paths) = 'array'),
    state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'passed', 'failed', 'over_budget', 'no_machine_fits', 'stopped', 'errored')),
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    started_at TEXT,
    finished_at TEXT,
    notice_pending INT NOT NULL DEFAULT false CHECK (notice_pending IN (0, 1)),
    bell INT NOT NULL DEFAULT false CHECK (bell IN (0, 1)),
    packing_machine_id TEXT,
    requested_suites TEXT NOT NULL DEFAULT '[]' CHECK (json_type(requested_suites) = 'array'),
    failure TEXT,
    CONSTRAINT test_runs_agent_together CHECK ((agent_id IS NULL) = (agent_machine_id IS NULL)),
    CONSTRAINT test_runs_finished CHECK ((finished_at IS NULL) = (state IN ('queued', 'running'))),
    CONSTRAINT test_runs_failure_check
    CHECK (failure IN ('folder_gone', 'not_a_git_repository', 'other_repository'))
) STRICT;

CREATE TABLE test_legs (
    run_id TEXT NOT NULL REFERENCES test_runs (id) ON DELETE CASCADE,
    suite_key TEXT NOT NULL,
    os TEXT NOT NULL CHECK (os IN ('linux', 'macos')),
    position INT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('waiting', 'listing', 'running', 'passed', 'failed', 'over_budget', 'no_machine_fits', 'not_affected', 'stopped', 'errored')),
    unmet TEXT NOT NULL DEFAULT '[]' CHECK (json_type(unmet) = 'array'),
    suite_budget_ms INT,
    test_budget_ms INT NOT NULL,
    items INT NOT NULL DEFAULT 0,
    archived_items_done INT NOT NULL DEFAULT 0,
    archived_items_failed INT NOT NULL DEFAULT 0,
    archived_test_ms INT NOT NULL DEFAULT 0,
    PRIMARY KEY (run_id, suite_key, os)
) STRICT;

CREATE TABLE test_jobs (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL,
    suite_key TEXT NOT NULL,
    os TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('list', 'part')),
    machine_id TEXT,
    list_job_id TEXT,
    state TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    sent_at TEXT,
    ended_at TEXT,
    item_count INT NOT NULL DEFAULT 0,
    list_pages INT,
    fault TEXT,
    prepare_ms INT,
    wall_ms INT,
    output TEXT,
    stop_requested INT NOT NULL DEFAULT false CHECK (stop_requested IN (0, 1)),
    stop_sent INT NOT NULL DEFAULT false CHECK (stop_sent IN (0, 1)),
    planned_ms INT NOT NULL DEFAULT 0,
    offline_since TEXT,
    archived_items_done INT NOT NULL DEFAULT 0,
    FOREIGN KEY (run_id, suite_key, os) REFERENCES test_legs (run_id, suite_key, os) ON DELETE CASCADE,
    CONSTRAINT test_jobs_state_check
    CHECK (state IN ('queued', 'sent', 'finished', 'errored', 'stopped', 'moved'))
) STRICT;

CREATE TABLE test_list_pages (
    job_id TEXT NOT NULL REFERENCES test_jobs (id) ON DELETE CASCADE,
    page INT NOT NULL,
    PRIMARY KEY (job_id, page)
) STRICT;

CREATE TABLE test_listed_items (
    job_id TEXT NOT NULL REFERENCES test_jobs (id) ON DELETE CASCADE,
    item TEXT NOT NULL,
    PRIMARY KEY (job_id, item)
) STRICT;

CREATE TABLE test_results (
    run_id TEXT NOT NULL REFERENCES test_runs (id) ON DELETE CASCADE,
    suite_key TEXT NOT NULL,
    os TEXT NOT NULL,
    item TEXT NOT NULL,
    job_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    outcome INT NOT NULL CHECK (outcome BETWEEN 1 AND 7),
    duration_ms INT NOT NULL CHECK (duration_ms >= 0),
    budget_ms INT NOT NULL,
    output TEXT,
    PRIMARY KEY (run_id, suite_key, os, item)
) STRICT;

CREATE TABLE test_part_items (
    job_id TEXT NOT NULL REFERENCES test_jobs (id) ON DELETE CASCADE,
    position INT NOT NULL,
    item TEXT NOT NULL,
    PRIMARY KEY (job_id, item),
    UNIQUE (job_id, position)
) STRICT;

CREATE TABLE test_item_history (
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    suite_key TEXT NOT NULL,
    os TEXT NOT NULL,
    item TEXT NOT NULL,
    durations_ms TEXT NOT NULL CHECK (json_array_length(durations_ms) BETWEEN 1 AND 5) CHECK (json_type(durations_ms) = 'array'),
    PRIMARY KEY (repository_id, suite_key, os, item)
) STRICT;

CREATE TABLE test_task_runs (
    task_id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL,
    test_ms INT NOT NULL,
    wall_ms INT NOT NULL
) STRICT;

CREATE TABLE test_repository_presets (
    repository_id TEXT PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    definition TEXT CHECK (octet_length(definition) BETWEEN 1 AND 16384),
    sha256 BLOB CHECK (octet_length(sha256) = 32),
    CONSTRAINT test_repository_presets_definition_together CHECK ((definition IS NULL) = (sha256 IS NULL))
) STRICT;

CREATE INDEX test_proposals_open ON test_proposals (repository_id, seen_at) WHERE decision IS NULL;

CREATE INDEX test_runs_repository ON test_runs (repository_id, created_at DESC);

CREATE INDEX test_runs_open ON test_runs (created_at) WHERE finished_at IS NULL;

CREATE INDEX test_runs_notices ON test_runs (id) WHERE notice_pending;

CREATE INDEX test_runs_bell ON test_runs (repository_id) WHERE bell;

CREATE INDEX test_jobs_queued ON test_jobs (created_at) WHERE state = 'queued';

CREATE INDEX test_jobs_machine ON test_jobs (machine_id) WHERE state = 'sent';

CREATE INDEX test_jobs_run ON test_jobs (run_id);

CREATE INDEX test_results_duration ON test_results (run_id, duration_ms DESC);

CREATE INDEX test_runs_finished ON test_runs (finished_at) WHERE finished_at IS NOT NULL;

CREATE INDEX test_runs_tree ON test_runs (repository_id, tree_id, created_at DESC, id DESC);

CREATE INDEX test_jobs_preparation ON test_jobs (suite_key, os, machine_id, ended_at DESC)
    WHERE prepare_ms IS NOT NULL AND state = 'finished';
