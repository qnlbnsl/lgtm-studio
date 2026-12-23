ALTER TABLE machines ADD COLUMN host_key BLOB CHECK (octet_length(host_key) = 32);

CREATE TABLE runner_hosts (host_key BLOB PRIMARY KEY CHECK (octet_length(host_key) = 32)) STRICT;

CREATE TABLE runner_invitations (
    id TEXT PRIMARY KEY,
    host_key BLOB NOT NULL REFERENCES runner_hosts (host_key),
    host_name TEXT NOT NULL CHECK (octet_length(host_name) <= 255),
    state TEXT NOT NULL CHECK (state IN ('open', 'canceled', 'joined', 'replaced')),
    requested_at TEXT NOT NULL,
    canceled_at TEXT,
    token_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    runs_agents INT NOT NULL DEFAULT false CHECK (runs_agents IN (0, 1)),
    runs_tests INT NOT NULL DEFAULT false CHECK (runs_tests IN (0, 1)),
    machine_id TEXT NOT NULL DEFAULT ''
) STRICT;
-- A computer has one current request. A new one replaces it.
CREATE UNIQUE INDEX runner_invitations_current ON runner_invitations (host_key) WHERE state <> 'replaced';
