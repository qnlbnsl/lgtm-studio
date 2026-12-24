-- Agent profiles and workflows are data since 2026-12-24. Every version is kept. A repository's
-- version is proposed until the owner approves it. The files of the server's folder and their
-- versions are gone.
DROP TABLE workflow_override_versions;
DROP TABLE workflow_overrides;
DROP TABLE workflow_folder;

CREATE TABLE definitions (
    kind TEXT NOT NULL CHECK (kind IN ('agent', 'workflow')),
    scope TEXT NOT NULL CHECK (scope IN ('global', 'repository')),
    -- Empty for a global definition.
    repository_id TEXT NOT NULL,
    id TEXT NOT NULL CHECK (octet_length(id) BETWEEN 1 AND 64),
    version INT NOT NULL CHECK (version >= 1),
    name TEXT NOT NULL,
    body BLOB NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 196608),
    sha256 BLOB NOT NULL CHECK (octet_length(sha256) = 32),
    state TEXT NOT NULL CHECK (state IN ('proposed', 'approved', 'rejected', 'retired', 'revoked')),
    -- The commit that a repository's version was read at. Empty for a version saved in Studio.
    source_commit TEXT NOT NULL DEFAULT '',
    -- The keyed request that saved the version. Empty for a version read from a repository.
    save_id TEXT NOT NULL DEFAULT '',
    saved_at TEXT NOT NULL,
    PRIMARY KEY (kind, scope, repository_id, id, version),
    CONSTRAINT definitions_repository CHECK ((scope = 'repository') = (repository_id <> ''))
) STRICT;

-- The workflow of a repository's later projects. A repository without a row uses the build loop.
CREATE TABLE workflow_choices (
    repository_id TEXT PRIMARY KEY,
    workflow_id TEXT NOT NULL CHECK (workflow_id <> '')
) STRICT;

-- A run keeps the version of its workflow. parent_run_id and parent_step_id name the run that
-- started it. They are empty for a run that a project starts.
CREATE TABLE workflow_runs (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    number INT NOT NULL CHECK (number >= 1),
    parent_run_id TEXT REFERENCES workflow_runs (id) ON DELETE CASCADE,
    parent_step_id TEXT,
    workflow_id TEXT NOT NULL,
    workflow_scope TEXT NOT NULL CHECK (workflow_scope IN ('shipped', 'global', 'repository')),
    workflow_repository_id TEXT NOT NULL,
    workflow_version INT NOT NULL,
    workflow_sha256 BLOB NOT NULL REFERENCES workflow_copies (sha256),
    -- The limit that the run started with, over all its agents.
    agent_limit INT NOT NULL CHECK (agent_limit >= 1),
    state TEXT NOT NULL CHECK (state IN ('open', 'finished', 'stopped')),
    started_at TEXT NOT NULL,
    ended_at TEXT,
    UNIQUE (project_id, number),
    CONSTRAINT workflow_runs_parent CHECK ((parent_run_id IS NULL) = (parent_step_id IS NULL))
) STRICT;
CREATE UNIQUE INDEX workflow_runs_open ON workflow_runs (project_id) WHERE state = 'open' AND parent_run_id IS NULL;

-- The profile that each place of a run keeps.
CREATE TABLE workflow_run_agents (
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    place TEXT NOT NULL,
    profile_id TEXT NOT NULL,
    profile_scope TEXT NOT NULL CHECK (profile_scope IN ('shipped', 'global', 'repository')),
    profile_repository_id TEXT NOT NULL,
    profile_version INT NOT NULL,
    body BLOB NOT NULL,
    agent_limit INT NOT NULL CHECK (agent_limit >= 1),
    PRIMARY KEY (run_id, place)
) STRICT;

-- The one current assignment of an agent. An agent outside a run has a profile and no place.
CREATE TABLE workflow_assignments (
    agent_id TEXT PRIMARY KEY,
    run_id TEXT REFERENCES workflow_runs (id) ON DELETE CASCADE,
    place TEXT NOT NULL,
    profile_id TEXT NOT NULL,
    profile_scope TEXT NOT NULL CHECK (profile_scope IN ('shipped', 'global', 'repository')),
    profile_repository_id TEXT NOT NULL,
    profile_version INT NOT NULL,
    body BLOB NOT NULL,
    step_id TEXT NOT NULL DEFAULT '',
    attempt INT NOT NULL DEFAULT 0,
    assigned_at TEXT NOT NULL
) STRICT;
CREATE INDEX workflow_assignments_run ON workflow_assignments (run_id);

CREATE TABLE workflow_run_steps (
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    step_id TEXT NOT NULL,
    attempt INT NOT NULL CHECK (attempt >= 1),
    state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'decision', 'done', 'blocked', 'failed')),
    agent_id TEXT NOT NULL DEFAULT '',
    result TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    ended_at TEXT,
    PRIMARY KEY (run_id, step_id, attempt)
) STRICT;

-- A start that waits for a place. The server tries it again when a place can be free.
CREATE TABLE workflow_queued_starts (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    lead_agent_id TEXT NOT NULL,
    place TEXT NOT NULL,
    -- What the agent will do: a task, a step, or the start of a team. A second start for the same
    -- work finds the first one.
    work TEXT NOT NULL,
    request BLOB NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('waiting', 'started', 'cancelled', 'refused')),
    reason TEXT NOT NULL,
    agent_id TEXT NOT NULL DEFAULT '',
    queued_at TEXT NOT NULL,
    ended_at TEXT
) STRICT;
CREATE UNIQUE INDEX workflow_queued_starts_work ON workflow_queued_starts (run_id, work) WHERE state = 'waiting';
