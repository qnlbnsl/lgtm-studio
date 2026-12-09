-- Reset and acknowledgement edits retain their actor even when they leave no ladder behind.
CREATE TABLE model_policy_edits (
 scope_kind text NOT NULL,
 scope_id text NOT NULL,
 revision bigint NOT NULL,
 author_user_id text NOT NULL,
 saved_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
 list_version text NOT NULL,
 policy bytea NOT NULL,
 PRIMARY KEY(scope_kind,scope_id,revision)
);
