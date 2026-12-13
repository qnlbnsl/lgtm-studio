CREATE TABLE notification_settings (
    id INT PRIMARY KEY CHECK (id = 1),
    revision INT NOT NULL CHECK (revision >= 1),
    settings BLOB
) STRICT;

CREATE TABLE notifications (
    id TEXT PRIMARY KEY,
    event INT NOT NULL,
    source_id TEXT NOT NULL CHECK (octet_length(source_id) BETWEEN 1 AND 512),
    source_key TEXT NOT NULL CHECK (octet_length(source_key) BETWEEN 1 AND 512),
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 256),
    route TEXT NOT NULL CHECK (octet_length(route) BETWEEN 1 AND 1024),
    created_at TEXT NOT NULL,
    read INT NOT NULL DEFAULT false CHECK (read IN (0, 1)),
    CONSTRAINT notifications_source UNIQUE (event, source_id),
    CONSTRAINT notifications_event_check CHECK (event BETWEEN 1 AND 8)
) STRICT;

CREATE TABLE notification_deliveries (
    notification_id TEXT NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    number INTEGER PRIMARY KEY AUTOINCREMENT,
    carrier INT NOT NULL CHECK (carrier >= 1),
    state INT NOT NULL,
    reason TEXT NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 512),
    at TEXT NOT NULL,
    UNIQUE (notification_id, number),
    CONSTRAINT notification_deliveries_state_check CHECK (state BETWEEN 1 AND 6)
) STRICT;

CREATE TABLE notification_carriers (
    notification_id TEXT NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    carrier INT NOT NULL CHECK (carrier IN (1, 2)),
    state INT NOT NULL CHECK (state BETWEEN 1 AND 6),
    reason TEXT NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 512),
    at TEXT NOT NULL,
    active INT NOT NULL CHECK (active IN (0, 1)),
    next_attempt_at TEXT,
    claimed_until TEXT,
    retries_left INT NOT NULL DEFAULT 1 CHECK (retries_left >= 0),
    PRIMARY KEY (notification_id, carrier),
    CHECK (NOT active OR state IN (1, 3)),
    CHECK ((state = 1) = (next_attempt_at IS NOT NULL)),
    CHECK (claimed_until IS NULL OR (active AND state = 1))
) STRICT;

CREATE INDEX notifications_newest ON notifications (created_at DESC, id DESC);

CREATE INDEX notification_carriers_due ON notification_carriers (next_attempt_at)
    WHERE active AND state = 1 AND claimed_until IS NULL;

CREATE INDEX notification_carriers_held ON notification_carriers (at) WHERE active AND state = 3;

CREATE INDEX notification_carriers_claimed ON notification_carriers (claimed_until) WHERE claimed_until IS NOT NULL;

INSERT INTO notification_settings (id, revision, settings) VALUES (1, 1, NULL);
