-- The labels on files of each repository. Stage 2, part 9, sprint J.
-- The owner labels a path of a repository "Personal" (1) or "Scratch" (2), numbered as FileLabel.
-- The path is relative to the repository's root, so every checkout and every machine shows the
-- same label. A label on a folder covers everything below it, and a path holds at most one label.
CREATE TABLE file_labels (
    repository_id text NOT NULL CHECK (repository_id <> ''),
    path text NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 4096),
    label smallint NOT NULL CHECK (label IN (1, 2)),
    PRIMARY KEY (repository_id, path)
);

-- The revision of a repository's labels, which grows with each change. The command FileLabels
-- carries it, and the client keeps the newest one.
CREATE TABLE file_label_revisions (
    repository_id text PRIMARY KEY CHECK (repository_id <> ''),
    revision bigint NOT NULL CHECK (revision > 0)
);

-- The requests of the tool request_personal_file. The request itself is a request of the Requests
-- part. An answered request is handed to the agent once, at its next call of the tool for the path.
CREATE TABLE personal_file_requests (
    request_id text PRIMARY KEY,
    agent_id text NOT NULL,
    path text NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 4096),
    handed boolean NOT NULL DEFAULT false
);
CREATE INDEX personal_file_requests_waiting ON personal_file_requests (agent_id, path) WHERE NOT handed;
