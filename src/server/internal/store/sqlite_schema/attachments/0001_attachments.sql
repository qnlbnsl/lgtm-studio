CREATE TABLE attachments (
    id TEXT PRIMARY KEY CHECK (id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    agent_id TEXT NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 255),
    declared_media_type TEXT NOT NULL CHECK (octet_length(declared_media_type) <= 255),
    size INT NOT NULL CHECK (size BETWEEN 1 AND 104857600),
    resized_from_bytes INT CHECK (resized_from_bytes > 0),
    received INT NOT NULL DEFAULT 0,
    digest_state BLOB NOT NULL,
    sha256 BLOB CHECK (octet_length(sha256) = 32),
    media_type TEXT CHECK (octet_length(media_type) BETWEEN 1 AND 128),
    kind TEXT CHECK (kind IN ('image', 'file')),
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    sent_start_id TEXT CHECK (sent_start_id <> ''),
    sent_item INT CHECK (sent_item > 0),
    sent_position INT CHECK (sent_position BETWEEN 1 AND 10),
    CONSTRAINT attachments_received CHECK (received BETWEEN 0 AND size),
    CONSTRAINT attachments_complete CHECK (
        (received = size) = (sha256 IS NOT NULL)
        AND (sha256 IS NULL) = (media_type IS NULL)
        AND (sha256 IS NULL) = (kind IS NULL)
    ),
    CONSTRAINT attachments_sent CHECK (
        (sent_item IS NULL) = (sent_start_id IS NULL)
        AND (sent_item IS NULL) = (sent_position IS NULL)
        AND (sent_item IS NULL OR sha256 IS NOT NULL)
    )
) STRICT;

CREATE TABLE attachment_parts (
    attachment_id TEXT NOT NULL REFERENCES attachments (id) ON DELETE CASCADE,
    at_byte INT NOT NULL CHECK (at_byte >= 0),
    data BLOB NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 1048576),
    PRIMARY KEY (attachment_id, at_byte)
) STRICT;

CREATE INDEX attachments_unsent ON attachments (agent_id) WHERE sent_item IS NULL;

CREATE INDEX attachments_unsent_age ON attachments (created_at) WHERE sent_item IS NULL;

CREATE UNIQUE INDEX attachments_message ON attachments (agent_id, sent_item, sent_position) WHERE sent_item IS NOT NULL;
