CREATE TABLE sign_ins (
    id TEXT PRIMARY KEY CHECK (id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'),
    harness TEXT NOT NULL,
    name TEXT NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 64),
    position INT NOT NULL CHECK (position >= 0),
    enabled INT NOT NULL DEFAULT true CHECK (enabled IN (0, 1)),
    default_model_id TEXT CHECK (default_model_id IS NULL OR octet_length(default_model_id) BETWEEN 1 AND 128),
    has_token INT NOT NULL DEFAULT false CHECK (has_token IN (0, 1)),
    revision INT NOT NULL DEFAULT 0 CHECK (revision >= 0),
    added_at TEXT NOT NULL,
    secret_changed_at TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'subscription' CHECK (kind IN ('subscription', 'key', 'platform')),
    platform TEXT,
    registry_id TEXT NOT NULL DEFAULT '' CHECK (registry_id = '' OR registry_id REGEXP '^[a-z0-9][a-z0-9_-]{0,127}$'),
    sync_session INT NOT NULL DEFAULT false CHECK (sync_session IN (0, 1)),
    document_revision INT NOT NULL DEFAULT 0,
    UNIQUE (id, harness),
    UNIQUE (harness, name),
    CONSTRAINT sign_ins_platform_kind CHECK (
        (kind = 'platform' AND platform IS NOT NULL AND platform IN ('bedrock', 'vertex', 'foundry')) OR
        (kind <> 'platform' AND platform IS NULL)
    ),
    CONSTRAINT sign_ins_harness_check
    CHECK (harness REGEXP '^[a-z0-9][a-z0-9_-]{0,127}$'),
    CONSTRAINT sign_ins_shared_session CHECK (
        document_revision >= 0 AND (document_revision = 0 OR (kind = 'subscription' AND has_token AND sync_session))
    )
) STRICT;

CREATE TABLE sign_in_machines (
    sign_in_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    machine_id TEXT NOT NULL CHECK (machine_id <> ''),
    state TEXT NOT NULL DEFAULT 'not_checked' CHECK (state IN ('not_checked', 'works', 'refused', 'signed_out')),
    checked_at TEXT,
    account TEXT CHECK (account IS NULL OR octet_length(account) <= 256),
    preferred INT NOT NULL DEFAULT false CHECK (preferred IN (0, 1)),
    has_session INT NOT NULL DEFAULT false CHECK (has_session IN (0, 1)),
    session_revision INT NOT NULL DEFAULT 0 CHECK (session_revision >= 0),
    harness_description BLOB,
    check_failure INT NOT NULL DEFAULT 0,
    description_revision INT NOT NULL DEFAULT 0 CHECK (description_revision >= 0),
    registry_check_id TEXT,
    retry_revision INT NOT NULL DEFAULT 0,
    retry_count INT NOT NULL DEFAULT 0,
    retry_after TEXT,
    PRIMARY KEY (sign_in_id, machine_id),
    FOREIGN KEY (sign_in_id, harness) REFERENCES sign_ins (id, harness) ON DELETE CASCADE,
    CHECK (check_failure BETWEEN 0 AND 8)
) STRICT;

CREATE TABLE sign_in_attempts (
    id TEXT PRIMARY KEY CHECK (id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'),
    sign_in_id TEXT NOT NULL REFERENCES sign_ins (id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL CHECK (machine_id <> ''),
    method TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('starting', 'waiting_for_owner', 'signed_in', 'expired', 'cancelled', 'failed')),
    stored INT NOT NULL DEFAULT false CHECK (stored IN (0, 1)),
    started_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    ended_at TEXT,
    error_message TEXT NOT NULL DEFAULT '' CHECK (octet_length(error_message) <= 1024 AND (state = 'failed' OR error_message = '')),
    verification_url TEXT CHECK (octet_length(verification_url) BETWEEN 9 AND 512 AND verification_url LIKE 'https://%'),
    user_code TEXT CHECK (user_code REGEXP '^[A-Za-z0-9-]{1,32}$'),
    reauth_revision INT NOT NULL DEFAULT 0
    CHECK (reauth_revision >= 0 AND (reauth_revision = 0 OR method = 'registry')),
    CHECK ((state IN ('starting', 'waiting_for_owner')) = (ended_at IS NULL)),
    CHECK ((verification_url IS NULL) = (user_code IS NULL)),
    CHECK (method = 'device_code' OR verification_url IS NULL),
    CHECK (ended_at IS NULL OR verification_url IS NULL),
    CONSTRAINT sign_in_attempts_method_check
    CHECK (method IN ('terminal', 'existing_folder', 'device_code', 'registry'))
) STRICT;

CREATE UNIQUE INDEX sign_in_machines_preferred ON sign_in_machines (machine_id, harness) WHERE preferred;

CREATE INDEX sign_in_machines_machine ON sign_in_machines (machine_id);

CREATE UNIQUE INDEX sign_in_attempts_open ON sign_in_attempts (sign_in_id) WHERE ended_at IS NULL;

CREATE INDEX sign_in_attempts_machine ON sign_in_attempts (machine_id);

-- A move shifts many positions before it moves the selected sign-in.
-- SQLite defers foreign keys, so the count at each occupied position
-- must return to one by the end of the transaction.
CREATE TABLE sign_in_position_limit (
    occupants INT PRIMARY KEY CHECK (occupants = 1)
) STRICT;

INSERT INTO sign_in_position_limit VALUES (1);

CREATE TABLE sign_in_positions (
    harness TEXT NOT NULL,
    position INT NOT NULL,
    occupants INT NOT NULL REFERENCES sign_in_position_limit (occupants) DEFERRABLE INITIALLY DEFERRED,
    PRIMARY KEY (harness, position)
) STRICT;

CREATE INDEX sign_ins_order ON sign_ins (harness, position);

CREATE TRIGGER sign_ins_reserve AFTER INSERT ON sign_ins
BEGIN
    INSERT INTO sign_in_positions VALUES (NEW.harness, NEW.position, 1)
        ON CONFLICT (harness, position) DO UPDATE SET occupants = occupants + 1;
END;

CREATE TRIGGER sign_ins_release AFTER DELETE ON sign_ins
BEGIN
    DELETE FROM sign_in_positions WHERE harness = OLD.harness AND position = OLD.position AND occupants = 1;
    UPDATE sign_in_positions SET occupants = occupants - 1 WHERE harness = OLD.harness AND position = OLD.position;
END;

CREATE TRIGGER sign_ins_move AFTER UPDATE OF harness, position ON sign_ins
BEGIN
    DELETE FROM sign_in_positions WHERE harness = OLD.harness AND position = OLD.position AND occupants = 1;
    UPDATE sign_in_positions SET occupants = occupants - 1 WHERE harness = OLD.harness AND position = OLD.position;
    INSERT INTO sign_in_positions VALUES (NEW.harness, NEW.position, 1)
        ON CONFLICT (harness, position) DO UPDATE SET occupants = occupants + 1;
END;
