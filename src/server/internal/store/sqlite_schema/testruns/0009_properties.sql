ALTER TABLE test_runs ADD COLUMN logic_hashes TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(logic_hashes));

-- SQLite requires a constant default for an added column on a populated
-- table. Copy the old rows through the new default in this transaction.
CREATE TABLE test_task_runs_new (
    task_id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL,
    test_ms INT NOT NULL,
    wall_ms INT NOT NULL,
    frozen_tests ANY NOT NULL DEFAULT '{}' CHECK (json_valid(frozen_tests)),
    admitted_at TEXT NOT NULL DEFAULT (lgtm_now())
) STRICT;
INSERT INTO test_task_runs_new (task_id, run_id, test_ms, wall_ms, frozen_tests)
SELECT task_id, run_id, test_ms, wall_ms, frozen_tests FROM test_task_runs;
DROP TABLE test_task_runs;
ALTER TABLE test_task_runs_new RENAME TO test_task_runs;

CREATE TABLE test_statement_properties (
    project_id text NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    sprint_id text NOT NULL,
    task_id text NOT NULL,
    admitted_at TEXT NOT NULL,
    statement_number integer NOT NULL CHECK (statement_number > 0),
    statement_revision integer NOT NULL CHECK (statement_revision > 0),
    statement_text text NOT NULL,
    run_id text NOT NULL,
    tree_id text NOT NULL,
    source_path text NOT NULL,
    source_sha256 text NOT NULL CHECK (source_sha256 REGEXP '^[0-9a-f]{64}$'),
    test_hashes TEXT NOT NULL CHECK (json_valid(test_hashes)),
    definition_sha256 BLOB NOT NULL CHECK (octet_length(definition_sha256) = 32),
    selection TEXT NOT NULL CHECK (json_valid(selection)),
    mutation_run_id text NOT NULL,
    byte_offset integer NOT NULL CHECK (byte_offset >= 0),
    line_number integer NOT NULL CHECK (line_number > 0),
    original text NOT NULL,
    replacement text NOT NULL,
    caught_by TEXT NOT NULL CHECK (json_array_length(caught_by) > 0),
    PRIMARY KEY (task_id, statement_number, statement_revision, mutation_run_id)
) STRICT;
CREATE INDEX test_properties_by_statement
    ON test_statement_properties (project_id, statement_number, source_path, admitted_at DESC);
