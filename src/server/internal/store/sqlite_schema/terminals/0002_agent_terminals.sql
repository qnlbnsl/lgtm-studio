CREATE TABLE terminals (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 64),
    place_kind TEXT NOT NULL CHECK (place_kind IN ('project', 'repository', 'machine')),
    place_id TEXT NOT NULL,
    checkout_kind TEXT CHECK (checkout_kind IN ('agent', 'folder')),
    checkout_id TEXT,
    machine_id TEXT NOT NULL,
    folder_label TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('starting', 'open', 'closing', 'ended')),
    opened_at TEXT NOT NULL,
    ended_at TEXT,
    exit_code INT,
    agent_id TEXT,
    owner_revision INT NOT NULL DEFAULT 0,
    CHECK ((checkout_kind IS NULL) = (checkout_id IS NULL)),
    CHECK ((state = 'ended') = (ended_at IS NOT NULL)),
    CHECK (agent_id IS NULL OR (checkout_kind = 'agent' AND checkout_id = agent_id)),
    CHECK (owner_revision = 0 OR agent_id IS NOT NULL)
) STRICT;

CREATE INDEX terminals_machine ON terminals (machine_id) WHERE state <> 'ended';

CREATE INDEX terminals_ended ON terminals (ended_at) WHERE state = 'ended';
