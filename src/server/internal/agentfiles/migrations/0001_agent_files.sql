-- The agent files of stage 2, part 10: the levels of guardrail texts, harness documents and
-- skills, their history, the names of the secrets of tool servers, the owner's decisions on the
-- instruction files of repositories, and what each agent's latest start received. The value of a
-- secret is kept in OpenBao under agent-secrets/<name>, never in these tables.

-- A level is the global level, the level of one repository or the level of one project. Its
-- content is the protocol buffer encoding of lgtm.v1.Level with its text, its mode, its documents
-- and its skills. The removal of a repository or a project removes its level and its history.
CREATE TABLE agent_file_levels (
    level_key text PRIMARY KEY CHECK (level_key = 'global' OR level_key ~ '^(repository|project):.+$'),
    repository_id text REFERENCES repositories (id) ON DELETE CASCADE,
    project_id text REFERENCES projects (id) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK (revision > 0),
    content bytea NOT NULL,
    changed_at timestamptz NOT NULL,
    CHECK (repository_id IS NULL OR project_id IS NULL),
    CHECK ((level_key = 'global') = (repository_id IS NULL AND project_id IS NULL))
);

-- Every save stores the level's whole content at its new revision (rule 38a). The server keeps
-- the last 200 revisions of each level.
CREATE TABLE agent_file_level_revisions (
    level_key text NOT NULL REFERENCES agent_file_levels (level_key) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK (revision > 0),
    content bytea NOT NULL,
    -- The parts that the save changed: text, document:<harness> or skill:<name>.
    changed text[] NOT NULL,
    changed_at timestamptz NOT NULL,
    PRIMARY KEY (level_key, revision)
);

-- The names of the secrets of tool servers (rule 15b). The values are in OpenBao.
CREATE TABLE agent_tool_secrets (
    name text PRIMARY KEY CHECK (name ~ '^[A-Z0-9_]{1,64}$'),
    changed_at timestamptz NOT NULL
);

-- The owner's decision on each content of a repository's instruction file (rules 34a to 34e).
CREATE TABLE repository_file_approvals (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    sha256 bytea NOT NULL CHECK (octet_length(sha256) = 32),
    name text NOT NULL CHECK (name IN ('CLAUDE.md', 'AGENTS.md')),
    decision text NOT NULL CHECK (decision IN ('waiting', 'approved', 'refused')),
    text text NOT NULL CHECK (octet_length(text) <= 32768),
    seen_at timestamptz NOT NULL,
    decided_at timestamptz,
    PRIMARY KEY (repository_id, sha256),
    CHECK ((decision = 'waiting') = (decided_at IS NULL))
);

-- What the latest start of each agent received beside its instructions (rules 21 and 38). The
-- files are the protocol buffer encoding of lgtm.link.v1.GetStartFilesResponse with every file.
-- The secrets are the names that the files reference, never their values.
CREATE TABLE agent_start_setups (
    agent_id text PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    machine_id text NOT NULL,
    start_id text NOT NULL CHECK (start_id <> ''),
    harness text NOT NULL,
    files bytea NOT NULL,
    files_sha256 bytea NOT NULL CHECK (octet_length(files_sha256) = 32),
    composition_sha256 bytea NOT NULL CHECK (octet_length(composition_sha256) = 32),
    secrets text[] NOT NULL,
    composed_at timestamptz NOT NULL,
    -- The protocol buffer encoding of lgtm.v1.RepositoryFile that AgentStarted named, without its
    -- text. Null until the start reports, and for a checkout without a repository file.
    repository_file bytea
);

-- The agents that "Restart changed agents" marked (rules 38e to 38i). The restart itself is the
-- renewal after a turn of the sign-ins; this mark gives the restart its note.
CREATE TABLE agent_setup_restarts (
    agent_id text PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE
);

-- "Restart changed agents" uses the renewal after a turn of part 6, rule 21, which an agent without
-- a sign-in of the server may now take too.
ALTER TABLE agents DROP CONSTRAINT agents_sign_in;
ALTER TABLE agents ADD CONSTRAINT agents_sign_in CHECK (
    (sign_in_id IS NULL) = (sign_in_revision IS NULL)
    AND (sign_in_id IS NULL OR sign_in_id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')
    AND (sign_in_revision IS NULL OR sign_in_revision >= 0)
    AND (sign_in_renewal IS NULL OR sign_in_renewal IN ('waiting', 'stopping'))
);
