-- Model preferences live in service settings or exactly one durable local scope.
CREATE TABLE model_default_scopes (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 project_id text UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
 repository_id text UNIQUE REFERENCES repositories(id) ON DELETE CASCADE,
 revision bigint NOT NULL CHECK(revision > 0),
 policy bytea NOT NULL,
 CHECK ((project_id IS NOT NULL)::integer + (repository_id IS NOT NULL)::integer = 1)
);
CREATE TABLE model_policy_migration (
 id smallint PRIMARY KEY CHECK(id=1),
 completed_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);
CREATE TABLE model_policy_migration_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 scope_kind text NOT NULL,
 scope_id text NOT NULL,
 source text NOT NULL,
 original bytea NOT NULL,
 needs_valid_choice boolean NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);
CREATE TABLE model_policy_resolutions (
 id text PRIMARY KEY,
 launch_id text NOT NULL,
 attempt_id text NOT NULL,
 request bytea NOT NULL,
 resolution bytea NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
 UNIQUE(launch_id,attempt_id)
);
CREATE TABLE model_policy_attention (
 id text PRIMARY KEY,
 scope_kind text NOT NULL,
 scope_id text NOT NULL,
 override_key text NOT NULL,
 override_revision bigint NOT NULL,
 source bytea NOT NULL,
 state text NOT NULL CHECK(state IN ('open','recovered','superseded','removed')),
 occurrence bigint NOT NULL DEFAULT 1,
 generation bigint NOT NULL DEFAULT 1,
 acknowledged boolean NOT NULL DEFAULT false,
 recovery_evidence bytea,
 recovered_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
 UNIQUE(scope_kind,scope_id,override_key,override_revision)
);
CREATE UNIQUE INDEX model_policy_attention_open ON model_policy_attention(scope_kind,scope_id,override_key,override_revision) WHERE state='open';
CREATE TABLE model_policy_attention_occurrences (
 item_id text NOT NULL REFERENCES model_policy_attention(id) ON DELETE CASCADE,
 occurrence bigint NOT NULL,
 opened_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
 closed_at timestamptz,
 close_reason text,
 recovery_evidence bytea,
 PRIMARY KEY(item_id,occurrence)
);
CREATE TABLE model_policy_attention_history (
 sequence bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
 id text PRIMARY KEY,
 item_id text NOT NULL REFERENCES model_policy_attention(id),
 occurrence bigint NOT NULL,
 launch_id text NOT NULL,
 resolution_id text NOT NULL REFERENCES model_policy_resolutions(id),
 attempt_id text NOT NULL,
 context bytea NOT NULL,
 fallback bytea NOT NULL,
 UNIQUE(item_id,resolution_id,attempt_id),
 FOREIGN KEY(item_id,occurrence) REFERENCES model_policy_attention_occurrences(item_id,occurrence)
);
