-- Each checkpoint commits with its project policy and audit rows.
CREATE TABLE model_policy_migration_scopes (
 scope text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE
);
