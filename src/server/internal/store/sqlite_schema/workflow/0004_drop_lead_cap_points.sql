CREATE TABLE workflow_copies (
    sha256 BLOB PRIMARY KEY CHECK (octet_length(sha256) = 32),
    body BLOB NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 196608),
    kept_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;

CREATE TABLE workflow_overrides (
    scope TEXT NOT NULL CHECK (scope IN ('service', 'repository')),
    repository_id TEXT NOT NULL,
    version INT NOT NULL CHECK (version >= 1),
    body BLOB NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 196608),
    saved_at TEXT NOT NULL,
    save_id TEXT NOT NULL,
    PRIMARY KEY (scope, repository_id),
    CONSTRAINT workflow_overrides_repository_key
    CHECK (scope <> 'repository' OR repository_id <> '')
) STRICT;

CREATE TABLE workflow_override_versions (
    scope TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    version INT NOT NULL CHECK (version >= 1),
    saved_at TEXT NOT NULL,
    PRIMARY KEY (scope, repository_id, version),
    FOREIGN KEY (scope, repository_id) REFERENCES workflow_overrides (scope, repository_id) ON DELETE CASCADE
) STRICT;

CREATE TABLE workflow_folder (
    id INT PRIMARY KEY CHECK (id) CHECK (id IN (0, 1)),
    folder TEXT NOT NULL CHECK (folder <> ''),
    initial_folder TEXT NOT NULL
) STRICT;
