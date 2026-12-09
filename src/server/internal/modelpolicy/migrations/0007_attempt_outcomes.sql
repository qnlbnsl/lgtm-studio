CREATE TABLE model_policy_attempts (
 resolution_id text PRIMARY KEY REFERENCES model_policy_resolutions(id),
 state text NOT NULL CHECK(state IN ('prepared','uncertain','started','refused','exhausted','ended')),
 refusal text NOT NULL DEFAULT '' CHECK(refusal IN ('','quota_exhausted','account_blocked')),
 retry_resolution_id text REFERENCES model_policy_resolutions(id),
 updated_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);
INSERT INTO model_policy_attempts(resolution_id,state) SELECT id,'uncertain' FROM model_policy_resolutions;

CREATE TABLE model_policy_refused_requests (
 request_identity text PRIMARY KEY,
 resolution_id text NOT NULL REFERENCES model_policy_resolutions(id)
);
