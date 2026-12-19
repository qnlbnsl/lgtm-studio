ALTER TABLE role_instructions RENAME TO old_role_instructions;
CREATE TABLE role_instructions (
    agent_id TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    start_id TEXT NOT NULL CHECK (start_id <> ''),
    role INT NOT NULL,
    text TEXT NOT NULL,
    CONSTRAINT role_instructions_role_check CHECK (role BETWEEN 1 AND 7),
    CONSTRAINT role_instructions_text_check CHECK (octet_length(text) <= 53248)
) STRICT;

INSERT INTO role_instructions SELECT * FROM old_role_instructions;
DROP TABLE old_role_instructions;
