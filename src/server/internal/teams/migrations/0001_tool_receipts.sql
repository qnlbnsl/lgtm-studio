-- The receipt of each tool call of an agent's start. A call that the client repeats after a lost
-- reply carries the same call identifier, and the server returns the stored reply instead of
-- acting again. The same identifier with another request is refused. A call of a later start
-- removes the receipts of the agent's earlier starts, because Link refuses their calls.
CREATE TABLE tool_call_receipts (
    agent_id text NOT NULL,
    start_id text NOT NULL,
    call_id text NOT NULL,
    request_sha256 bytea NOT NULL CHECK (octet_length(request_sha256) = 32),
    reply bytea NOT NULL CHECK (octet_length(reply) <= 65536),
    PRIMARY KEY (agent_id, start_id, call_id)
);
