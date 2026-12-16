-- Only the server hands a renewal to a client. Credentials stay in protected storage.
CREATE TABLE sign_in_renewals (
    sign_in_id text PRIMARY KEY REFERENCES sign_ins(id) ON DELETE CASCADE,
    machine_id text NOT NULL,
    renewal_id text NOT NULL,
    base_revision bigint NOT NULL,
    expires_ms bigint NOT NULL
);

ALTER TABLE sign_ins ADD COLUMN renew_after_ms bigint;
