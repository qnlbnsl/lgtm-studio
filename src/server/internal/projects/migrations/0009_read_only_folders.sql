-- Stage 2, part 12: the further folders that the sandbox gives a project's agents to read and not
-- to write. At most 16 paths, each absolute or beginning with "~/", and each at most 1,024 bytes.
ALTER TABLE projects ADD COLUMN read_only_folders text[] NOT NULL DEFAULT '{}'
    CHECK (cardinality(read_only_folders) <= 16);
