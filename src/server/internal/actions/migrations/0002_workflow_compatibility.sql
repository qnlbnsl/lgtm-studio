ALTER TABLE action_runs
    ADD COLUMN event_name text NOT NULL DEFAULT '',
    ADD COLUMN event_payload bytea,
    ADD COLUMN attempt smallint NOT NULL DEFAULT 1 CHECK (attempt IN (1, 2)),
    ADD COLUMN workflow_name text NOT NULL DEFAULT '',
    ADD COLUMN concurrency_group text NOT NULL DEFAULT '',
    ADD COLUMN cancel_in_progress boolean NOT NULL DEFAULT false;

CREATE INDEX action_runs_concurrency ON action_runs
    (repository_id, concurrency_group, created_at, id)
    WHERE concurrency_group <> '';

ALTER TABLE action_files ADD COLUMN workflow_options bytea;

ALTER TABLE action_triggers ADD COLUMN event_commit text NOT NULL DEFAULT '';
