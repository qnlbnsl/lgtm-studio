INSERT INTO test_run_classes VALUES ('mutation');

ALTER TABLE test_runs ADD COLUMN mutation_state TEXT NOT NULL DEFAULT 'unavailable'
    CHECK (mutation_state IN ('unavailable', 'pending', 'passed', 'failed', 'inconclusive'))
    CHECK (class <> 'mutation' OR (scope = 1 AND agent_id IS NULL AND NOT bell));
ALTER TABLE test_runs ADD COLUMN mutation_findings TEXT NOT NULL DEFAULT '[]'
    CHECK (json_type(mutation_findings) = 'array');

CREATE TABLE test_mutations (
    parent_id text NOT NULL REFERENCES test_runs(id) ON DELETE CASCADE,
    run_id text PRIMARY KEY REFERENCES test_runs(id) ON DELETE CASCADE,
    source_path text NOT NULL,
    source_sha256 BLOB NOT NULL CHECK (octet_length(source_sha256) = 32),
    byte_offset integer NOT NULL CHECK (byte_offset >= 0),
    line_number integer NOT NULL CHECK (line_number > 0),
    original text NOT NULL,
    replacement text NOT NULL,
    state text NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'caught', 'survived', 'inconclusive')),
    caught_by TEXT NOT NULL DEFAULT '[]' CHECK (json_type(caught_by) = 'array'),
    CHECK ((state = 'caught') = (json_array_length(caught_by) > 0)),
    UNIQUE (parent_id, source_path, byte_offset)
) STRICT;

-- Read the ledger by repository, tree and approved definition. Never update
-- an old proof to describe another tree. A new definition invalidates it.
CREATE VIEW test_property_ledger AS
SELECT b.repository_id, b.project_id, b.tree_id, b.definition_sha256,
       m.parent_id, m.source_path, m.source_sha256, c.selection, b.test_hashes,
       m.run_id AS mutation_run_id, m.line_number, m.byte_offset, m.original,
       m.replacement, m.caught_by, m.state AS edit_state,
       CASE WHEN d.sha256 IS DISTINCT FROM b.definition_sha256 THEN 'stale'
            ELSE b.mutation_state END AS proof_state
FROM test_mutations m
JOIN test_runs b ON b.id = m.parent_id
JOIN test_runs c ON c.id = m.run_id
LEFT JOIN test_definitions d ON d.repository_id = b.repository_id;
