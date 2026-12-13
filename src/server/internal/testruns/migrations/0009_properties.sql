-- Each checked tree has its own file hashes. The admitted time belongs to
-- the task, which can accept a run long after its last test finished.
ALTER TABLE test_runs ADD COLUMN logic_hashes jsonb NOT NULL DEFAULT '{}';
ALTER TABLE test_task_runs ADD COLUMN admitted_at timestamptz NOT NULL DEFAULT clock_timestamp();

-- Snapshot the accepted statement and evidence together. A review can accept
-- a later version without rewriting earlier proof. Keep the identities of
-- the original and failing runs even after detailed test results expire.
CREATE TABLE test_statement_properties (
    project_id text NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    sprint_id text NOT NULL,
    task_id text NOT NULL,
    admitted_at timestamptz NOT NULL,
    statement_number integer NOT NULL CHECK (statement_number > 0),
    statement_revision integer NOT NULL CHECK (statement_revision > 0),
    statement_text text NOT NULL,
    run_id text NOT NULL,
    tree_id text NOT NULL,
    source_path text NOT NULL,
    source_sha256 text NOT NULL CHECK (source_sha256 ~ '^[0-9a-f]{64}$'),
    test_hashes jsonb NOT NULL,
    definition_sha256 bytea NOT NULL CHECK (octet_length(definition_sha256) = 32),
    selection jsonb NOT NULL,
    mutation_run_id text NOT NULL,
    byte_offset integer NOT NULL CHECK (byte_offset >= 0),
    line_number integer NOT NULL CHECK (line_number > 0),
    original text NOT NULL,
    replacement text NOT NULL,
    caught_by text[] NOT NULL CHECK (cardinality(caught_by) > 0),
    PRIMARY KEY (task_id, statement_number, statement_revision, mutation_run_id)
);
CREATE INDEX test_properties_by_statement
    ON test_statement_properties (project_id, statement_number, source_path, admitted_at DESC);
