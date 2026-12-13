-- A lost reply must retry the same changing call and the same worktree.
-- A completed copy survives failure of the final keyed write.
CREATE TABLE chat_promotion_stages (
    promotion_id text PRIMARY KEY,
    project_id text NOT NULL UNIQUE,
    lead_id text NOT NULL UNIQUE,
    call_id text NOT NULL UNIQUE,
    fingerprint text NOT NULL CHECK (fingerprint <> ''),
    lease_id text,
    lease_until timestamptz,
    session_ready boolean,
    CHECK ((lease_id IS NULL) = (lease_until IS NULL)),
    CHECK (session_ready IS NULL OR lease_id IS NULL)
);
