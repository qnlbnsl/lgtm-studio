CREATE TABLE mockup_revisions (
    scope text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    agent_id text NOT NULL,
    machine_id text NOT NULL,
    checkout_path text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    approved_at timestamptz,
    record bytea NOT NULL,
    PRIMARY KEY (scope, revision)
);

CREATE TABLE mockup_screens (
    scope text NOT NULL,
    revision bigint NOT NULL,
    screen_id text NOT NULL,
    screen_revision bigint NOT NULL CHECK (screen_revision > 0),
    status integer NOT NULL CHECK (status BETWEEN 1 AND 3),
    fingerprint bytea NOT NULL,
    agent_id text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (scope, revision, screen_id),
    FOREIGN KEY (scope, revision) REFERENCES mockup_revisions (scope, revision) ON DELETE CASCADE
);
CREATE INDEX mockup_screens_by_id ON mockup_screens (scope, screen_id, screen_revision, revision);

CREATE TABLE mockup_changes (
    scope text NOT NULL,
    id text NOT NULL,
    screen_id text NOT NULL,
    from_rev bigint NOT NULL,
    to_rev bigint NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    agent_id text NOT NULL,
    seen boolean NOT NULL DEFAULT false,
    PRIMARY KEY (scope, id)
);
CREATE INDEX mockup_changes_by_time ON mockup_changes (scope, changed_at DESC, id);

-- A comment of the owner has no agent and answers nothing. An agent's reply answers the first
-- comment of its thread and may name a revision of that comment's screen.
CREATE TABLE mockup_comments (
    scope text NOT NULL,
    id bigint GENERATED ALWAYS AS IDENTITY,
    screen_id text NOT NULL,
    text text NOT NULL,
    written_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    agent_id text NOT NULL DEFAULT '',
    reply_to bigint,
    rev bigint CHECK (rev > 0),
    PRIMARY KEY (scope, id),
    FOREIGN KEY (scope, reply_to) REFERENCES mockup_comments (scope, id) ON DELETE CASCADE,
    CHECK ((reply_to IS NULL) = (agent_id = '')),
    CHECK (rev IS NULL OR reply_to IS NOT NULL)
);

CREATE TABLE design_file_revisions (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK (revision > 0),
    agent_id text NOT NULL,
    machine_id text NOT NULL,
    checkout_path text NOT NULL,
    record bytea NOT NULL,
    PRIMARY KEY (repository_id, revision)
);
