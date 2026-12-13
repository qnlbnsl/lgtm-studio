CREATE TABLE feed (
    position INTEGER PRIMARY KEY AUTOINCREMENT,
    topic TEXT NOT NULL CHECK (topic <> ''),
    scope TEXT NOT NULL,
    key TEXT NOT NULL CHECK (key <> ''),
    change TEXT NOT NULL CHECK (change IN ('saved', 'removed')),
    written_at TEXT NOT NULL DEFAULT (lgtm_now()),
    retention_started_at TEXT
) STRICT;

CREATE TABLE feed_retention (
    singleton INT PRIMARY KEY CHECK (singleton) CHECK (singleton IN (0, 1)),
    pruned_through INT NOT NULL CHECK (pruned_through >= 0)
) STRICT;

CREATE TABLE receipts (
    principal_hash BLOB NOT NULL CHECK (octet_length(principal_hash) = 32),
    request_key TEXT NOT NULL CHECK (octet_length(request_key) BETWEEN 1 AND 256),
    fingerprint_version INT NOT NULL CHECK (fingerprint_version > 0),
    request_hash BLOB NOT NULL CHECK (octet_length(request_hash) = 32),
    reply BLOB NOT NULL CHECK (octet_length(reply) <= 65536),
    written_at TEXT NOT NULL DEFAULT (lgtm_now()),
    retention_started_at TEXT,
    held INT NOT NULL DEFAULT false CHECK (held IN (0, 1)),
    PRIMARY KEY (principal_hash, request_key)
) STRICT;

CREATE INDEX receipts_retention_idx
    ON receipts (retention_started_at, principal_hash, request_key);

INSERT INTO feed_retention (singleton, pruned_through) VALUES (true, 0);

-- The writer opens a guard only for a flush or a prune in its transaction.
CREATE TABLE feed_guard (
    operation TEXT PRIMARY KEY CHECK (operation IN ('flush', 'prune'))
) STRICT;

CREATE TRIGGER feed_check_insert BEFORE INSERT ON feed
WHEN NOT EXISTS (SELECT 1 FROM feed_guard WHERE operation = 'flush')
BEGIN
    SELECT RAISE(ABORT, 'feed_requires_store_flush');
END;

CREATE TRIGGER feed_check_update BEFORE UPDATE ON feed
WHEN NOT EXISTS (SELECT 1 FROM feed_guard WHERE operation = 'prune')
BEGIN
    SELECT RAISE(ABORT, 'feed_requires_store_prune');
END;

CREATE TRIGGER feed_check_delete BEFORE DELETE ON feed
BEGIN
    SELECT RAISE(ABORT, 'feed_requires_store_prune')
        WHERE NOT EXISTS (SELECT 1 FROM feed_guard WHERE operation = 'prune');
    SELECT RAISE(ABORT, 'feed_delete_requires_watermark')
        WHERE NOT EXISTS (SELECT 1 FROM feed_retention WHERE singleton AND pruned_through >= OLD.position);
END;
