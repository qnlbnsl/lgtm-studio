-- The shipped settings selected from the last source evaluated without an approved file.
-- A source that matches no preset clears the selection in the same row.
CREATE TABLE test_repository_presets (
    repository_id text PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    definition text CHECK (octet_length(definition) BETWEEN 1 AND 16384),
    sha256 bytea CHECK (octet_length(sha256) = 32),
    CONSTRAINT test_repository_presets_definition_together CHECK ((definition IS NULL) = (sha256 IS NULL))
);
