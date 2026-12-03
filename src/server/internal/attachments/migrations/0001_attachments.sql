-- The files that the owner attaches to a message of an agent. Stage 2, part 8.
-- An upload arrives in parts, each a row of its own. Nothing of an upload touches a folder of the
-- server's disk. The name is display text and never a path.
CREATE TABLE attachments (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    -- A sent attachment lives as long as its agent's thread.
    agent_id text NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 255),
    -- The type that the page declared, kept for nothing but a diagnostic.
    declared_media_type text NOT NULL CHECK (octet_length(declared_media_type) <= 255),
    size bigint NOT NULL CHECK (size BETWEEN 1 AND 104857600),
    resized_from_bytes bigint CHECK (resized_from_bytes > 0),
    received bigint NOT NULL DEFAULT 0,
    -- The state of the SHA-256 digest over the bytes received so far.
    digest_state bytea NOT NULL,
    -- Set together when the last byte arrives.
    sha256 bytea CHECK (octet_length(sha256) = 32),
    media_type text CHECK (octet_length(media_type) BETWEEN 1 AND 128),
    kind text CHECK (kind IN ('image', 'file')),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    -- Set together when a message names the attachment: the start that received the message's
    -- command, the message's item and the attachment's place in the message, from 1.
    sent_start_id text CHECK (sent_start_id <> ''),
    sent_item bigint CHECK (sent_item > 0),
    sent_position smallint CHECK (sent_position BETWEEN 1 AND 10),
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
);

CREATE INDEX attachments_unsent ON attachments (agent_id) WHERE sent_item IS NULL;
CREATE INDEX attachments_unsent_age ON attachments (created_at) WHERE sent_item IS NULL;
CREATE UNIQUE INDEX attachments_message ON attachments (agent_id, sent_item, sent_position) WHERE sent_item IS NOT NULL;

-- One part of an upload, at the offset of its first byte.
CREATE TABLE attachment_parts (
    attachment_id text NOT NULL REFERENCES attachments (id) ON DELETE CASCADE,
    at_byte bigint NOT NULL CHECK (at_byte >= 0),
    data bytea NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 1048576),
    PRIMARY KEY (attachment_id, at_byte)
);
