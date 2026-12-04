-- The sign-ins of harnesses that the server holds. Stage 2, part 6.
-- The secret of a sign-in is kept in OpenBao, never in these tables: a token under
-- sign-ins/<id>, and the session of one machine under sign-ins/<id>/machines/<machine id>.
CREATE TABLE sign_ins (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'),
    harness text NOT NULL CHECK (harness IN ('claude', 'codex', 'antigravity', 'cursor')),
    name text NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 64),
    -- The place in the order of its harness, from 0, without gaps.
    position integer NOT NULL CHECK (position >= 0),
    enabled boolean NOT NULL DEFAULT true,
    default_model_id text CHECK (default_model_id IS NULL OR octet_length(default_model_id) BETWEEN 1 AND 128),
    -- True while OpenBao holds a token that serves every machine.
    has_token boolean NOT NULL DEFAULT false,
    -- Raised by one with each change of the token.
    revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
    added_at timestamptz NOT NULL,
    secret_changed_at timestamptz NOT NULL,
    UNIQUE (id, harness),
    UNIQUE (harness, name),
    UNIQUE (harness, position) DEFERRABLE INITIALLY DEFERRED
);

-- The state of a sign-in on one machine. A row exists once the machine has a session, an outcome,
-- a mark for new agents or a sign-out. The removal of a machine deletes its rows through the
-- server, which first deletes the sessions from OpenBao.
CREATE TABLE sign_in_machines (
    sign_in_id text NOT NULL,
    harness text NOT NULL,
    machine_id text NOT NULL CHECK (machine_id <> ''),
    state text NOT NULL DEFAULT 'not_checked' CHECK (state IN ('not_checked', 'works', 'refused', 'signed_out')),
    checked_at timestamptz,
    account text CHECK (account IS NULL OR octet_length(account) <= 256),
    preferred boolean NOT NULL DEFAULT false,
    -- True while OpenBao holds this machine's session of the sign-in.
    has_session boolean NOT NULL DEFAULT false,
    -- Raised by one with each change of the session.
    session_revision bigint NOT NULL DEFAULT 0 CHECK (session_revision >= 0),
    PRIMARY KEY (sign_in_id, machine_id),
    FOREIGN KEY (sign_in_id, harness) REFERENCES sign_ins (id, harness) ON DELETE CASCADE
);

-- At most one sign-in of a harness is the one for new agents on a machine.
CREATE UNIQUE INDEX sign_in_machines_preferred ON sign_in_machines (machine_id, harness) WHERE preferred;
CREATE INDEX sign_in_machines_machine ON sign_in_machines (machine_id);
