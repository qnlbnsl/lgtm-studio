-- Immutable assignment authority is separate from mutable process state.
CREATE TABLE model_policy_assignments (
 id text PRIMARY KEY,
 agent_id text NOT NULL,
 task_id text NOT NULL DEFAULT '',
 start_id text NOT NULL,
 pair_id text NOT NULL DEFAULT '',
 resolution_id text NOT NULL REFERENCES model_policy_resolutions(id),
 resolution bytea NOT NULL,
 request bytea NOT NULL,
 state text NOT NULL CHECK(state IN ('active','blocked','completed','cancelled')),
 blocking_reason text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);
CREATE UNIQUE INDEX model_policy_active_agent ON model_policy_assignments(agent_id) WHERE state='active';
CREATE TABLE model_policy_agent_selections (
 agent_id text NOT NULL,
 start_id text NOT NULL,
 selection bytea NOT NULL,
 created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
 PRIMARY KEY(agent_id,start_id)
);
CREATE TABLE model_policy_continuations (
 id text PRIMARY KEY,
 assignment_id text NOT NULL REFERENCES model_policy_assignments(id),
 evidence bytea NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);
CREATE TABLE model_policy_message_bindings (
 agent_id text NOT NULL,
 item_number bigint NOT NULL,
 binding bytea NOT NULL,
 validation bytea,
 resolution_id text REFERENCES model_policy_resolutions(id),
 PRIMARY KEY(agent_id,item_number)
);
CREATE TABLE model_policy_wakes (
 post_id text NOT NULL,
 agent_id text NOT NULL,
 binding bytea,
 outcome bytea NOT NULL,
 PRIMARY KEY(post_id,agent_id)
);
CREATE TABLE model_policy_grants (
 id text PRIMARY KEY,
 grant_record bytea NOT NULL,
 consumed_resolution_id text UNIQUE REFERENCES model_policy_resolutions(id),
 thread_agent_id text NOT NULL DEFAULT '',
 user_message_item bigint NOT NULL DEFAULT 0
);
CREATE INDEX model_policy_grant_message ON model_policy_grants(thread_agent_id,user_message_item,id DESC);
CREATE TABLE model_policy_post_authors (
 post_id text PRIMARY KEY,
 binding bytea
);

CREATE TABLE model_policy_pairs (
 id text PRIMARY KEY,
 build_task_id text NOT NULL,
 tests_task_id text NOT NULL,
 build_revision bigint NOT NULL,
 tests_revision bigint NOT NULL,
 result bytea NOT NULL,
 blocked boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);
CREATE INDEX model_policy_pair_tasks ON model_policy_pairs(build_task_id,tests_task_id,created_at DESC);
CREATE TABLE model_policy_generations (
 call_id text PRIMARY KEY,
 machine_id text NOT NULL,
 resolution_id text NOT NULL REFERENCES model_policy_resolutions(id),
 request bytea NOT NULL,
 observation bytea,
 blocked boolean NOT NULL DEFAULT false
);
CREATE TABLE model_policy_project_intents (
 id text PRIMARY KEY,
 repository_id text NOT NULL,
 user_id text NOT NULL,
 goal_digest bytea NOT NULL,
 work_area integer NOT NULL,
 expires_at timestamptz NOT NULL,
 consumed_assignment_id text
);
CREATE TABLE model_policy_thread_notes (
 agent_id text NOT NULL,
 item_number bigint NOT NULL,
 note bytea NOT NULL,
 PRIMARY KEY(agent_id,item_number)
);
