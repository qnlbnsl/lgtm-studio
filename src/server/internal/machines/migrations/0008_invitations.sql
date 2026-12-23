-- The identity of the computer that a machine runs on, as the runner reported it at its join.
ALTER TABLE machines ADD COLUMN host_key bytea;
ALTER TABLE machines ADD CONSTRAINT machines_host_key_length CHECK (octet_length(host_key) = 32);

-- One row for each computer. A join and a request lock it, so that two at once are decided in turn.
CREATE TABLE runner_hosts (host_key bytea PRIMARY KEY CHECK (octet_length(host_key) = 32));

-- The owner's requests to add the computer that a desktop runs on.
CREATE TABLE runner_invitations (
    id text PRIMARY KEY,
    host_key bytea NOT NULL REFERENCES runner_hosts (host_key),
    host_name text NOT NULL CHECK (octet_length(host_name) <= 255),
    state text NOT NULL CHECK (state IN ('open', 'canceled', 'joined', 'replaced')),
    requested_at timestamptz NOT NULL,
    canceled_at timestamptz,
    token_id text NOT NULL DEFAULT '',
    name text NOT NULL DEFAULT '',
    runs_agents boolean NOT NULL DEFAULT false,
    runs_tests boolean NOT NULL DEFAULT false,
    machine_id text NOT NULL DEFAULT '');
-- A computer has one current request. A new one replaces it.
CREATE UNIQUE INDEX runner_invitations_current ON runner_invitations (host_key) WHERE state <> 'replaced';
