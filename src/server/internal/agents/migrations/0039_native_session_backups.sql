CREATE TABLE native_session_backups (
    id text PRIMARY KEY,
    agent_id text NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    session_id text NOT NULL,
    harness text NOT NULL,
    sign_in_id text NOT NULL,
    filename text NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest) = 32),
    ciphertext bytea NOT NULL,
    saved_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE native_session_heads (
    agent_id text PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    backup_id text NOT NULL REFERENCES native_session_backups(id) ON DELETE CASCADE
);
CREATE TABLE native_session_restores (
    agent_id text PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    backup_id text NOT NULL REFERENCES native_session_backups(id) ON DELETE CASCADE
);
CREATE INDEX native_session_restores_backup ON native_session_restores(backup_id);
