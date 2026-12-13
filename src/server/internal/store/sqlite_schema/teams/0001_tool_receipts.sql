CREATE TABLE tool_call_receipts (
    agent_id TEXT NOT NULL,
    start_id TEXT NOT NULL,
    call_id TEXT NOT NULL,
    request_sha256 BLOB NOT NULL CHECK (octet_length(request_sha256) = 32),
    reply BLOB NOT NULL CHECK (octet_length(reply) <= 65536),
    PRIMARY KEY (agent_id, start_id, call_id)
) STRICT;
