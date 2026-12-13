CREATE TABLE mockup_revisions (
    scope TEXT NOT NULL,
    revision INT NOT NULL CHECK (revision > 0),
    agent_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    checkout_path TEXT NOT NULL,
    recorded_at TEXT NOT NULL DEFAULT (lgtm_now()),
    approved_at TEXT,
    record BLOB NOT NULL,
    PRIMARY KEY (scope, revision)
) STRICT;

CREATE TABLE mockup_screens (
    scope TEXT NOT NULL,
    revision INT NOT NULL,
    screen_id TEXT NOT NULL,
    screen_revision INT NOT NULL CHECK (screen_revision > 0),
    status INT NOT NULL CHECK (status BETWEEN 1 AND 3),
    fingerprint BLOB NOT NULL,
    agent_id TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (scope, revision, screen_id),
    FOREIGN KEY (scope, revision) REFERENCES mockup_revisions (scope, revision) ON DELETE CASCADE
) STRICT;

CREATE TABLE mockup_changes (
    scope TEXT NOT NULL,
    id TEXT NOT NULL,
    screen_id TEXT NOT NULL,
    from_rev INT NOT NULL,
    to_rev INT NOT NULL,
    changed_at TEXT NOT NULL DEFAULT (lgtm_now()),
    agent_id TEXT NOT NULL,
    seen INT NOT NULL DEFAULT false CHECK (seen IN (0, 1)),
    PRIMARY KEY (scope, id)
) STRICT;

CREATE TABLE mockup_comments (
    scope TEXT NOT NULL,
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    screen_id TEXT NOT NULL,
    text TEXT NOT NULL,
    written_at TEXT NOT NULL DEFAULT (lgtm_now()),
    agent_id TEXT NOT NULL DEFAULT '',
    reply_to INT,
    rev INT CHECK (rev > 0),
    UNIQUE (scope, id),
    FOREIGN KEY (scope, reply_to) REFERENCES mockup_comments (scope, id) ON DELETE CASCADE,
    CHECK ((reply_to IS NULL) = (agent_id = '')),
    CHECK (rev IS NULL OR reply_to IS NOT NULL)
) STRICT;

CREATE TABLE design_file_revisions (
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    revision INT NOT NULL CHECK (revision > 0),
    agent_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    checkout_path TEXT NOT NULL,
    record BLOB NOT NULL,
    PRIMARY KEY (repository_id, revision)
) STRICT;

CREATE INDEX mockup_screens_by_id ON mockup_screens (scope, screen_id, screen_revision, revision);

CREATE INDEX mockup_changes_by_time ON mockup_changes (scope, changed_at DESC, id);
