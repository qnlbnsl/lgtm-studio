CREATE TABLE file_labels (
    repository_id TEXT NOT NULL CHECK (repository_id <> ''),
    path TEXT NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 4096),
    label INT NOT NULL CHECK (label IN (1, 2)),
    PRIMARY KEY (repository_id, path)
) STRICT;

CREATE TABLE file_label_revisions (
    repository_id TEXT PRIMARY KEY CHECK (repository_id <> ''),
    revision INT NOT NULL CHECK (revision > 0)
) STRICT;

CREATE TABLE personal_file_requests (
    request_id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    path TEXT NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 4096),
    handed INT NOT NULL DEFAULT false CHECK (handed IN (0, 1))
) STRICT;

CREATE INDEX personal_file_requests_waiting ON personal_file_requests (agent_id, path) WHERE NOT handed;
