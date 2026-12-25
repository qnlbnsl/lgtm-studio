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
    -- The version that this one started from, and the suggestion, the withdrawal or the revert that it is.
    origin BLOB,
    -- The content before a version with such a cause.
    before_body BLOB,
    -- The exact files of a repository's version, as the commit or the save has them.
    files BLOB,
    saved_at TEXT NOT NULL,
    -- When the owner revoked the version. A run that began after that has nothing from it.
    revoked_at TEXT,
    PRIMARY KEY (kind, scope, repository_id, id, version),
    CONSTRAINT definitions_repository CHECK ((scope = 'repository') = (repository_id <> ''))
) STRICT;

-- The definitions of the commit that Studio read last from a repository, also those that no version
-- waits for. A definition whose files are not valid has the reason in place of its content.
CREATE TABLE definition_commits (
    repository_id TEXT NOT NULL CHECK (repository_id <> ''),
    kind TEXT NOT NULL CHECK (kind IN ('agent', 'workflow')),
    id TEXT NOT NULL,
    sha256 BLOB CHECK (octet_length(sha256) = 32),
    problem TEXT NOT NULL,
    PRIMARY KEY (repository_id, kind, id),
    CONSTRAINT definition_commits_content CHECK ((sha256 IS NULL) = (problem <> ''))
) STRICT;

-- The workflow of a repository's later projects. A repository without a row uses the build loop.
CREATE TABLE workflow_choices (
    repository_id TEXT PRIMARY KEY,
    workflow_id TEXT NOT NULL CHECK (workflow_id <> '')
) STRICT;

-- A run keeps the version of its workflow. A child run is bound to one attempt of one step of its
-- parent, and to the request that asked for it. A repeated request finds the same child, and a child
-- of an earlier attempt has no authority and no result. A run that a project starts has no parent.
CREATE TABLE workflow_runs (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    -- A child has the number of the run that the project started.
    number INT NOT NULL CHECK (number >= 1),
    -- The run that the project started, which is the run itself without a parent. A lock of it locks
    -- every run under it.
    root_run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    parent_run_id TEXT REFERENCES workflow_runs (id) ON DELETE CASCADE,
    parent_step_id TEXT,
    parent_attempt INT CHECK (parent_attempt >= 1),
    parent_request TEXT CHECK (parent_request <> ''),
    workflow_id TEXT NOT NULL,
    workflow_scope TEXT NOT NULL CHECK (workflow_scope IN ('shipped', 'global', 'repository')),
    workflow_repository_id TEXT NOT NULL,
    workflow_version INT NOT NULL,
    workflow_sha256 BLOB NOT NULL REFERENCES workflow_copies (sha256),
    state TEXT NOT NULL CHECK (state IN ('open', 'finished', 'stopped')),
    started_at TEXT NOT NULL,
    ended_at TEXT,
    -- True when the attempt or the run above ended this run before its own end.
    ended_above INT NOT NULL DEFAULT 0 CHECK (ended_above IN (0, 1)),
    CONSTRAINT workflow_runs_parent CHECK (
        (parent_run_id IS NULL AND parent_step_id IS NULL AND parent_attempt IS NULL AND parent_request IS NULL)
        OR (parent_run_id IS NOT NULL AND parent_step_id IS NOT NULL AND parent_attempt IS NOT NULL AND parent_request IS NOT NULL)
    )
) STRICT;
CREATE UNIQUE INDEX workflow_runs_open ON workflow_runs (project_id) WHERE state = 'open' AND parent_run_id IS NULL;
CREATE UNIQUE INDEX workflow_runs_number ON workflow_runs (project_id, number) WHERE parent_run_id IS NULL;
CREATE INDEX workflow_runs_root ON workflow_runs (root_run_id);
CREATE UNIQUE INDEX workflow_runs_child ON workflow_runs (parent_run_id, parent_step_id, parent_attempt, parent_request);

-- The profile that each place of a run keeps.
CREATE TABLE workflow_run_agents (
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    place TEXT NOT NULL,
    profile_id TEXT NOT NULL,
    profile_scope TEXT NOT NULL CHECK (profile_scope IN ('shipped', 'global', 'repository')),
    profile_repository_id TEXT NOT NULL,
    profile_version INT NOT NULL,
    body BLOB NOT NULL,
    PRIMARY KEY (run_id, place)
) STRICT;

-- When an agent of a run first opened a session with a version of a profile. The run of a repository's
-- own agent takes new versions, so it can have received several.
CREATE TABLE workflow_run_receipts (
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    profile_id TEXT NOT NULL,
    profile_scope TEXT NOT NULL,
    profile_repository_id TEXT NOT NULL,
    profile_version INT NOT NULL,
    received_at TEXT NOT NULL,
    PRIMARY KEY (run_id, profile_id, profile_scope, profile_repository_id, profile_version)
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
    -- True when the profile or the place lets the agent work only at the read-only level.
    read_only INT NOT NULL DEFAULT 0 CHECK (read_only IN (0, 1)),
    -- The level that such an agent was given and does not use. The agents that it starts, and the later
    -- steps when it leads the project, get at most this level. Null for an agent at the level it was given.
    granted_level INT,
    -- True when the server ended the agent and kept its folder for the rest of the run.
    folder_kept INT NOT NULL DEFAULT 0 CHECK (folder_kept IN (0, 1)),
    -- When an agent outside a run first opened a session with the profile.
    received_at TEXT,
    assigned_at TEXT NOT NULL
) STRICT;
CREATE INDEX workflow_assignments_run ON workflow_assignments (run_id);

CREATE TABLE workflow_run_steps (
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    step_id TEXT NOT NULL,
    attempt INT NOT NULL CHECK (attempt >= 1),
    -- A void attempt was built on a result that was refused later. It counts for nothing.
    state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'decision', 'done', 'blocked', 'failed', 'void')),
    -- The attempts of the earlier steps whose results this attempt uses, for example draft:2,plan:1.
    inputs TEXT NOT NULL DEFAULT '',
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

-- The limits that a run started with, by the kind of what is limited. An empty place is the limit of
-- the whole run. A run without a row for a kind has no limit of it.
CREATE TABLE workflow_run_limits (
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    resource TEXT NOT NULL CHECK (resource IN ('agent', 'test', 'action', 'runner_request')),
    place TEXT NOT NULL DEFAULT '',
    amount INT NOT NULL CHECK (amount >= 1),
    PRIMARY KEY (run_id, resource, place)
) STRICT;

-- What a run holds against its limits: one row for one agent, test run, action run or request to a
-- machine, which holder names. A row counts against its run and against every ancestor of the run.
-- The row is written with the thing that it counts, so a restart neither loses nor doubles it.
CREATE TABLE workflow_reservations (
    resource TEXT NOT NULL CHECK (resource IN ('agent', 'test', 'action', 'runner_request')),
    holder TEXT NOT NULL CHECK (holder <> ''),
    run_id TEXT NOT NULL REFERENCES workflow_runs (id) ON DELETE CASCADE,
    place TEXT NOT NULL DEFAULT '',
    reserved_at TEXT NOT NULL,
    released_at TEXT,
    PRIMARY KEY (resource, holder)
) STRICT;
CREATE INDEX workflow_reservations_held ON workflow_reservations (run_id, resource) WHERE released_at IS NULL;
