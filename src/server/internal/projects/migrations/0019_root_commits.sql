-- An attached folder and its repository are identified by the set of root commits of their history
-- (issue 2033, review round 1). The set is sorted, without repeats, and holds at most 32 Git object
-- identifiers. An empty set means that the server knows no roots yet. The stored first commit stays
-- as the least root, and it seeds the set of each existing row.
ALTER TABLE repository_folders
    ADD COLUMN root_commits text[] NOT NULL DEFAULT '{}'
        CHECK (cardinality(root_commits) <= 32 AND array_position(root_commits, NULL) IS NULL);
UPDATE repository_folders SET root_commits = ARRAY[first_commit] WHERE first_commit IS NOT NULL;

ALTER TABLE repositories
    ADD COLUMN root_commits text[] NOT NULL DEFAULT '{}'
        CHECK (cardinality(root_commits) <= 32 AND array_position(root_commits, NULL) IS NULL);
UPDATE repositories SET root_commits = ARRAY[first_commit] WHERE first_commit IS NOT NULL;
