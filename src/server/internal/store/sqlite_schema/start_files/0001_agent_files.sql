CREATE TABLE agent_file_levels (
    level_key TEXT PRIMARY KEY CHECK (level_key = 'global' OR level_key REGEXP '^(repository|project):.+$'),
    repository_id TEXT REFERENCES repositories (id) ON DELETE CASCADE,
    project_id TEXT REFERENCES projects (id) ON DELETE CASCADE,
    revision INT NOT NULL CHECK (revision > 0),
    content BLOB NOT NULL,
    changed_at TEXT NOT NULL,
    CHECK (repository_id IS NULL OR project_id IS NULL),
    CHECK ((level_key = 'global') = (repository_id IS NULL AND project_id IS NULL))
) STRICT;

CREATE TABLE agent_file_level_revisions (
    level_key TEXT NOT NULL REFERENCES agent_file_levels (level_key) ON DELETE CASCADE,
    revision INT NOT NULL CHECK (revision > 0),
    content BLOB NOT NULL,
    changed TEXT NOT NULL CHECK (json_type(changed) = 'array'),
    changed_at TEXT NOT NULL,
    PRIMARY KEY (level_key, revision)
) STRICT;

CREATE TABLE agent_tool_secrets (
    name TEXT PRIMARY KEY CHECK (name REGEXP '^[A-Z0-9_]{1,64}$'),
    changed_at TEXT NOT NULL
) STRICT;

CREATE TABLE repository_file_approvals (
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    sha256 BLOB NOT NULL CHECK (octet_length(sha256) = 32),
    name TEXT NOT NULL CHECK (name IN ('CLAUDE.md', 'AGENTS.md')),
    decision TEXT NOT NULL CHECK (decision IN ('waiting', 'approved', 'refused')),
    text TEXT NOT NULL CHECK (octet_length(text) <= 32768),
    seen_at TEXT NOT NULL,
    decided_at TEXT,
    PRIMARY KEY (repository_id, sha256),
    CHECK ((decision = 'waiting') = (decided_at IS NULL))
) STRICT;

CREATE TABLE agent_start_setups (
    agent_id TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    start_id TEXT NOT NULL CHECK (start_id <> ''),
    harness TEXT NOT NULL,
    files BLOB NOT NULL,
    files_sha256 BLOB NOT NULL CHECK (octet_length(files_sha256) = 32),
    composition_sha256 BLOB NOT NULL CHECK (octet_length(composition_sha256) = 32),
    secrets TEXT NOT NULL CHECK (json_type(secrets) = 'array'),
    composed_at TEXT NOT NULL,
    repository_file BLOB
) STRICT;

CREATE TABLE agent_setup_restarts (
    agent_id TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE
) STRICT;
