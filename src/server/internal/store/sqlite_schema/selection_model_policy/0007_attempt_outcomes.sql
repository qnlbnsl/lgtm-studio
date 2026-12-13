CREATE TABLE model_default_scopes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
    repository_id TEXT UNIQUE REFERENCES repositories(id) ON DELETE CASCADE,
    revision INT NOT NULL CHECK(revision > 0),
    policy BLOB NOT NULL,
    CHECK ((project_id IS NOT NULL) + (repository_id IS NOT NULL) = 1)
) STRICT;

CREATE TABLE model_policy_migration (
    id INT PRIMARY KEY CHECK(id=1),
    completed_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE model_policy_migration_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    scope_kind TEXT NOT NULL,
    scope_id TEXT NOT NULL,
    source TEXT NOT NULL,
    original BLOB NOT NULL,
    needs_valid_choice INT NOT NULL CHECK (needs_valid_choice IN (0, 1)),
    recorded_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE model_policy_resolutions (
    id TEXT PRIMARY KEY,
    launch_id TEXT NOT NULL,
    attempt_id TEXT NOT NULL,
    request BLOB NOT NULL,
    resolution BLOB NOT NULL,
    recorded_at TEXT NOT NULL DEFAULT (lgtm_now()),
    UNIQUE(launch_id,attempt_id)
) STRICT;

CREATE TABLE model_policy_attention (
    id TEXT PRIMARY KEY,
    scope_kind TEXT NOT NULL,
    scope_id TEXT NOT NULL,
    override_key TEXT NOT NULL,
    override_revision INT NOT NULL,
    source BLOB NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('open','recovered','superseded','removed')),
    occurrence INT NOT NULL DEFAULT 1,
    generation INT NOT NULL DEFAULT 1,
    acknowledged INT NOT NULL DEFAULT false CHECK (acknowledged IN (0, 1)),
    recovery_evidence BLOB,
    recovered_at TEXT,
    updated_at TEXT NOT NULL DEFAULT (lgtm_now()),
    UNIQUE(scope_kind,scope_id,override_key,override_revision)
) STRICT;

CREATE TABLE model_policy_attention_occurrences (
    item_id TEXT NOT NULL REFERENCES model_policy_attention(id) ON DELETE CASCADE,
    occurrence INT NOT NULL,
    opened_at TEXT NOT NULL DEFAULT (lgtm_now()),
    closed_at TEXT,
    close_reason TEXT,
    recovery_evidence BLOB,
    PRIMARY KEY(item_id,occurrence)
) STRICT;

CREATE TABLE model_policy_attention_history (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    item_id TEXT NOT NULL REFERENCES model_policy_attention(id),
    occurrence INT NOT NULL,
    launch_id TEXT NOT NULL,
    resolution_id TEXT NOT NULL REFERENCES model_policy_resolutions(id),
    attempt_id TEXT NOT NULL,
    context BLOB NOT NULL,
    fallback BLOB NOT NULL,
    UNIQUE(item_id,resolution_id,attempt_id),
    FOREIGN KEY(item_id,occurrence) REFERENCES model_policy_attention_occurrences(item_id,occurrence)
) STRICT;

CREATE TABLE model_policy_edits (
    scope_kind TEXT NOT NULL,
    scope_id TEXT NOT NULL,
    revision INT NOT NULL,
    author_user_id TEXT NOT NULL,
    saved_at TEXT NOT NULL DEFAULT (lgtm_now()),
    list_version TEXT NOT NULL,
    policy BLOB NOT NULL,
    PRIMARY KEY(scope_kind,scope_id,revision)
) STRICT;

CREATE TABLE model_policy_migration_scopes (
    scope TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE
) STRICT;

CREATE TABLE model_policy_assignments (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    task_id TEXT NOT NULL DEFAULT '',
    start_id TEXT NOT NULL,
    pair_id TEXT NOT NULL DEFAULT '',
    resolution_id TEXT NOT NULL REFERENCES model_policy_resolutions(id),
    resolution BLOB NOT NULL,
    request BLOB NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('active','blocked','completed','cancelled')),
    blocking_reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE model_policy_agent_selections (
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    selection BLOB NOT NULL,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY(agent_id,start_id)
) STRICT;

CREATE TABLE model_policy_continuations (
    id TEXT PRIMARY KEY,
    assignment_id TEXT NOT NULL REFERENCES model_policy_assignments(id),
    evidence BLOB NOT NULL,
    recorded_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE model_policy_message_bindings (
    agent_id TEXT NOT NULL,
    item_number INT NOT NULL,
    binding BLOB NOT NULL,
    validation BLOB,
    resolution_id TEXT REFERENCES model_policy_resolutions(id),
    PRIMARY KEY(agent_id,item_number)
) STRICT;

CREATE TABLE model_policy_wakes (
    post_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    binding BLOB,
    outcome BLOB NOT NULL,
    PRIMARY KEY(post_id,agent_id)
) STRICT;

CREATE TABLE model_policy_grants (
    id TEXT PRIMARY KEY,
    grant_record BLOB NOT NULL,
    consumed_resolution_id TEXT UNIQUE REFERENCES model_policy_resolutions(id),
    thread_agent_id TEXT NOT NULL DEFAULT '',
    user_message_item INT NOT NULL DEFAULT 0,
    classification_revision INT NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE model_policy_post_authors (
    post_id TEXT PRIMARY KEY,
    binding BLOB
) STRICT;

CREATE TABLE model_policy_pairs (
    id TEXT PRIMARY KEY,
    build_task_id TEXT NOT NULL,
    tests_task_id TEXT NOT NULL,
    build_revision INT NOT NULL,
    tests_revision INT NOT NULL,
    result BLOB NOT NULL,
    blocked INT NOT NULL DEFAULT false CHECK (blocked IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    build_assignment_id TEXT NOT NULL DEFAULT '',
    tests_assignment_id TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE model_policy_generations (
    call_id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    resolution_id TEXT NOT NULL REFERENCES model_policy_resolutions(id),
    request BLOB NOT NULL,
    observation BLOB,
    blocked INT NOT NULL DEFAULT false CHECK (blocked IN (0, 1))
) STRICT;

CREATE TABLE model_policy_project_intents (
    id TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    goal_digest BLOB NOT NULL,
    work_area INT NOT NULL,
    expires_at TEXT NOT NULL,
    consumed_assignment_id TEXT
) STRICT;

CREATE TABLE model_policy_thread_notes (
    agent_id TEXT NOT NULL,
    item_number INT NOT NULL,
    note BLOB NOT NULL,
    PRIMARY KEY(agent_id,item_number)
) STRICT;

CREATE TABLE model_policy_attempts (
    resolution_id TEXT PRIMARY KEY REFERENCES model_policy_resolutions(id),
    state TEXT NOT NULL CHECK(state IN ('prepared','uncertain','started','refused','exhausted','ended')),
    refusal TEXT NOT NULL DEFAULT '' CHECK(refusal IN ('','quota_exhausted','account_blocked')),
    retry_resolution_id TEXT REFERENCES model_policy_resolutions(id),
    updated_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE model_policy_refused_requests (
    request_identity TEXT PRIMARY KEY,
    resolution_id TEXT NOT NULL REFERENCES model_policy_resolutions(id)
) STRICT;

CREATE UNIQUE INDEX model_policy_attention_open ON model_policy_attention(scope_kind,scope_id,override_key,override_revision) WHERE state='open';

CREATE UNIQUE INDEX model_policy_active_agent ON model_policy_assignments(agent_id) WHERE state='active';

CREATE INDEX model_policy_grant_message ON model_policy_grants(thread_agent_id,user_message_item,id DESC);

CREATE INDEX model_policy_pair_tasks ON model_policy_pairs(build_task_id,tests_task_id,created_at DESC);

CREATE UNIQUE INDEX model_policy_adhoc_builder ON model_policy_pairs(build_assignment_id) WHERE build_assignment_id<>'' AND NOT blocked;
