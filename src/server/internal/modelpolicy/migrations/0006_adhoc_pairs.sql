ALTER TABLE model_policy_pairs ADD COLUMN build_assignment_id text NOT NULL DEFAULT '';
ALTER TABLE model_policy_pairs ADD COLUMN tests_assignment_id text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX model_policy_adhoc_builder ON model_policy_pairs(build_assignment_id) WHERE build_assignment_id<>'' AND NOT blocked;
