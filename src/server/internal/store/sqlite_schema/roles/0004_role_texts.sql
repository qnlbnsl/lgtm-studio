CREATE TABLE role_instructions (
    agent_id TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    start_id TEXT NOT NULL CHECK (start_id <> ''),
    role INT NOT NULL,
    text TEXT NOT NULL,
    CONSTRAINT role_instructions_role_check CHECK (role BETWEEN 1 AND 6),
    CONSTRAINT role_instructions_text_check CHECK (octet_length(text) <= 53248)
) STRICT;

CREATE TABLE role_texts (
    role INT PRIMARY KEY CHECK (role BETWEEN 1 AND 6),
    text TEXT NOT NULL CHECK (octet_length(text) BETWEEN 1 AND 24576),
    changed_at TEXT NOT NULL
) STRICT;
