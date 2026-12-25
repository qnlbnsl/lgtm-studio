-- A workspace is a named group of repositories with one shared instruction text.
CREATE TABLE workspaces (
    id text COLLATE "C" PRIMARY KEY,
    name text NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 128),
    instructions text NOT NULL CHECK (octet_length(instructions) <= 12288),
    revision bigint NOT NULL CHECK (revision > 0)
);
CREATE TABLE workspace_repositories (
    workspace_id text COLLATE "C" NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repository_id text COLLATE "C" NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    position int NOT NULL CHECK (position BETWEEN 0 AND 7),
    PRIMARY KEY (workspace_id, repository_id)
);
CREATE INDEX workspace_repositories_repository ON workspace_repositories(repository_id);
