-- A delivery can expire before it has a commit. Only a skipped run may omit it.
ALTER TABLE action_runs DROP CONSTRAINT action_runs_state_check;
ALTER TABLE action_runs ADD CHECK (state BETWEEN 1 AND 7);
ALTER TABLE action_runs DROP CONSTRAINT action_runs_commit_check;
ALTER TABLE action_runs ADD CHECK ((state=7 AND commit='') OR commit ~ '^([0-9a-f]{40}|[0-9a-f]{64})$');
ALTER TABLE action_runs ADD COLUMN studio_event_key text NOT NULL DEFAULT '';
ALTER TABLE action_runs ADD COLUMN studio_retry_at bigint NOT NULL DEFAULT 0;
ALTER TABLE studio_deliveries ADD COLUMN retry_at bigint NOT NULL DEFAULT 0;
ALTER TABLE studio_deliveries ADD COLUMN attempts integer NOT NULL DEFAULT 0;
CREATE INDEX studio_waiting ON studio_deliveries (subscription_id, retry_at);
CREATE INDEX studio_queued ON action_runs (repository_id, studio_retry_at) WHERE state=1 AND NOT sent AND subscription_id<>'';

CREATE TABLE action_database (
    singleton integer PRIMARY KEY CHECK (singleton=1),
    identity_key text NOT NULL
);
