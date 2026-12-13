CREATE TABLE git_remote_operations (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    folder_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    checkout_path TEXT NOT NULL,
    accepted_head TEXT NOT NULL,
    operation INT NOT NULL CHECK (operation IN (1, 2, 3)),
    state INT NOT NULL CHECK (state BETWEEN 1 AND 12),
    head TEXT,
    failure TEXT NOT NULL DEFAULT '' CHECK (octet_length(failure) <= 512),
    dispatched INT NOT NULL DEFAULT false CHECK (dispatched IN (0, 1)),
    command_id TEXT UNIQUE
) STRICT;

CREATE UNIQUE INDEX git_remote_active_checkout ON git_remote_operations (machine_id, checkout_path)
WHERE state IN (9, 12);
