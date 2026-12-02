-- Stage 1, part 5, change c: the merge of a work project's branch into its merge target, and the
-- reads of a repository's base branch. Both are folder operations on the machine of the
-- repository's main checkout.

-- A project has at most one merge. A new request replaces a declined, refused or merged one. An
-- approval of the owner holds until the merge succeeds or the owner declines.
CREATE TABLE project_merges (
    project_id text PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    state text NOT NULL CHECK (state IN ('waiting', 'merging', 'merged', 'refused', 'declined')),
    target text NOT NULL CHECK (octet_length(target) BETWEEN 1 AND 255),
    message text CHECK (octet_length(message) BETWEEN 1 AND 4096),
    approved boolean NOT NULL DEFAULT false,
    requested_at timestamptz NOT NULL,
    decided_at timestamptz,
    -- The latest MergeBranch that the server sent. A report or an outcome of an older command
    -- matches nothing.
    machine_id text,
    operation_id text UNIQUE,
    command_id text UNIQUE,
    merge_commit text CHECK (octet_length(merge_commit) BETWEEN 1 AND 128),
    merged_at timestamptz,
    -- The number of the public MergeRefusalReason.
    refusal smallint CHECK (refusal BETWEEN 1 AND 12),
    conflicted_paths text[] NOT NULL DEFAULT '{}' CHECK (cardinality(conflicted_paths) <= 50),
    conflicted_paths_cut boolean NOT NULL DEFAULT false,
    decline_note text CHECK (octet_length(decline_note) BETWEEN 1 AND 1024),
    CONSTRAINT project_merges_sent CHECK (
        state <> 'merging' OR (machine_id IS NOT NULL AND operation_id IS NOT NULL AND command_id IS NOT NULL)
    ),
    CONSTRAINT project_merges_refused CHECK ((state = 'refused') = (refusal IS NOT NULL)),
    CONSTRAINT project_merges_merged CHECK ((state = 'merged') = (merged_at IS NOT NULL) AND (state = 'merged' OR merge_commit IS NULL)),
    CONSTRAINT project_merges_conflicts CHECK (
        state = 'refused' OR (cardinality(conflicted_paths) = 0 AND NOT conflicted_paths_cut)
    ),
    CONSTRAINT project_merges_declined CHECK (state = 'declined' OR decline_note IS NULL)
);

-- The reads of the base branch that ReadBaseBranch waits on.
CREATE TABLE branch_log_operations (
    id text PRIMARY KEY,
    machine_id text NOT NULL,
    repository_id text NOT NULL,
    request_key text NOT NULL,
    command_id text NOT NULL UNIQUE,
    state text NOT NULL CHECK (state IN ('open', 'succeeded', 'failed')),
    reply bytea,
    failure text,
    CONSTRAINT branch_log_operations_result CHECK (
        (state = 'open' AND reply IS NULL AND failure IS NULL)
        OR (state = 'succeeded' AND reply IS NOT NULL AND failure IS NULL)
        OR (state = 'failed' AND reply IS NULL AND failure IS NOT NULL)
    )
);

CREATE INDEX branch_log_operations_open_machine
    ON branch_log_operations (machine_id) WHERE state = 'open';
