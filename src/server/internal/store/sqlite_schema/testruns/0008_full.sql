ALTER TABLE test_runs ADD COLUMN full_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE test_runs ADD COLUMN full_certified INT NOT NULL DEFAULT false CHECK (full_certified IN (0, 1));
ALTER TABLE test_runs ADD COLUMN index_gaps BLOB;

CREATE INDEX test_full_candidates ON test_runs (repository_id, project_id, full_branch, created_at DESC)
    WHERE class = 'full' AND scope = 2;

-- A project may be merged repeatedly. Its current request is not a history.
CREATE TABLE test_base_merges (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    branch text NOT NULL,
    project_id text NOT NULL,
    merge_commit text NOT NULL,
    merged_at TEXT NOT NULL,
    paths TEXT NOT NULL DEFAULT '[]' CHECK (json_type(paths) = 'array'),
    paths_known INT NOT NULL DEFAULT false CHECK (paths_known IN (0, 1)),
    PRIMARY KEY (repository_id, branch, merge_commit)
) STRICT;
CREATE INDEX test_base_merges_time ON test_base_merges (repository_id, branch, merged_at);

INSERT INTO test_base_merges (repository_id, branch, project_id, merge_commit, merged_at)
SELECT p.repository_id, m.target, m.project_id, m.merge_commit, m.merged_at
FROM project_merges m JOIN projects p ON p.id = m.project_id
JOIN repositories r ON r.id = p.repository_id
WHERE m.state = 'merged' AND m.merge_commit IS NOT NULL AND m.target = r.main_branch
ON CONFLICT DO NOTHING;

-- The start of a passing run bounds the merges it can cover. A merge while
-- tests run remains visible even if that run passes later.
CREATE TABLE test_full_progress (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    branch text NOT NULL,
    through_at TEXT NOT NULL,
    PRIMARY KEY (repository_id, branch)
) STRICT;
