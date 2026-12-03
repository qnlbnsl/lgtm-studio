-- The overrides of the workflow as the owner edits them, stage 2, part 9. Each override is a file:
-- the service's in the owner's folder, and a repository's in the .lgtm folder of its main checkout.
-- The last 20 versions of each are whole copies in a folder versions beside the file.
--
-- A row records the latest version of an override and its bytes. A repository's file lives on a
-- machine, so the copy here is what plans a sprint, inside the write that plans it, and what a
-- project uses while the machine is offline. The service's file is read from the owner's folder.
CREATE TABLE workflow_overrides (
    scope text NOT NULL CHECK (scope IN ('service', 'repository')),
    -- Empty for the service's override.
    repository_id text NOT NULL CHECK ((scope = 'service') = (repository_id = '')),
    version integer NOT NULL CHECK (version >= 1),
    body bytea NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 196608),
    saved_at timestamptz NOT NULL,
    -- The identifier of the receipt of the save that made this version, so that the same request
    -- under the same key answers with this version.
    save_id text NOT NULL,
    PRIMARY KEY (scope, repository_id)
);

-- The versions that are kept beside each override's file, at most 20 of each.
CREATE TABLE workflow_override_versions (
    scope text NOT NULL,
    repository_id text NOT NULL,
    version integer NOT NULL CHECK (version >= 1),
    saved_at timestamptz NOT NULL,
    PRIMARY KEY (scope, repository_id, version),
    FOREIGN KEY (scope, repository_id) REFERENCES workflow_overrides (scope, repository_id) ON DELETE CASCADE
);
