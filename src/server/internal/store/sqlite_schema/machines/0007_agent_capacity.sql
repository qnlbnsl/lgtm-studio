CREATE TABLE machines (
    id TEXT PRIMARY KEY CHECK (id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    public_key BLOB NOT NULL CHECK (octet_length(public_key) = 32),
    host_name TEXT NOT NULL CHECK (octet_length(host_name) <= 255),
    name TEXT NOT NULL DEFAULT '' CHECK (octet_length(name) <= 64),
    approval TEXT NOT NULL CHECK (approval IN ('waiting', 'approved')),
    state_revision INT NOT NULL CHECK (state_revision >= 1),
    hosts_server INT NOT NULL DEFAULT false CHECK (hosts_server IN (0, 1)),
    token_id TEXT NOT NULL,
    joined_at TEXT NOT NULL DEFAULT (lgtm_now()),
    approved_at TEXT,
    facts BLOB,
    harnesses BLOB,
    harnesses_scanned INT NOT NULL DEFAULT false CHECK (harnesses_scanned IN (0, 1)),
    last_seen_at TEXT,
    last_address TEXT NOT NULL DEFAULT '',
    isolation BLOB,
    isolation_at TEXT,
    runs_agents INT NOT NULL DEFAULT true CHECK (runs_agents IN (0, 1)),
    runs_tests INT NOT NULL DEFAULT false CHECK (runs_tests IN (0, 1)),
    test_slots INT NOT NULL DEFAULT 0 CHECK (test_slots BETWEEN 0 AND 4096),
    test_tools BLOB,
    test_memory_cap INT CHECK (test_memory_cap IN (0, 1)),
    owner_agent_limit INT,
    CONSTRAINT machines_approved_name_set CHECK (approval <> 'approved' OR name <> ''),
    CONSTRAINT machines_isolation_together CHECK ((isolation IS NULL) = (isolation_at IS NULL)),
    CONSTRAINT machines_one_role CHECK (runs_agents OR runs_tests),
    CONSTRAINT machines_test_tools_together CHECK ((test_tools IS NULL) = (test_memory_cap IS NULL)),
    CONSTRAINT machines_owner_agent_limit_check CHECK (owner_agent_limit BETWEEN 1 AND 8192)
) STRICT;

CREATE TABLE client_join_tokens (
    id TEXT PRIMARY KEY,
    secret_sha256 BLOB NOT NULL CHECK (octet_length(secret_sha256) = 32),
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    hosts_server INT NOT NULL DEFAULT false CHECK (hosts_server IN (0, 1)),
    revoked_at TEXT,
    used_at TEXT,
    used_key BLOB CHECK (used_key IS NULL OR octet_length(used_key) = 32),
    used_by TEXT,
    CONSTRAINT client_join_tokens_use_together CHECK (
    (used_at IS NULL) = (used_key IS NULL) AND (used_key IS NULL) = (used_by IS NULL))
) STRICT;

CREATE UNIQUE INDEX machines_approved_name ON machines (lower(name)) WHERE approval = 'approved';

CREATE UNIQUE INDEX machines_one_per_token ON machines (token_id);
