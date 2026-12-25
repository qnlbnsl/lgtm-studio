-- A workspace is a named group of repositories with one shared instruction text.
CREATE TABLE workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 128),
    instructions TEXT NOT NULL CHECK (octet_length(instructions) <= 12288),
    revision INT NOT NULL CHECK (revision > 0)
) STRICT;
CREATE TABLE workspace_repositories (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repository_id TEXT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    position INT NOT NULL CHECK (position BETWEEN 0 AND 7),
    PRIMARY KEY (workspace_id, repository_id)
) STRICT;
CREATE INDEX workspace_repositories_repository ON workspace_repositories(repository_id);
