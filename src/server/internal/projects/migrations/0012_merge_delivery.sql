ALTER TABLE project_merges
    ADD COLUMN local_reason text NOT NULL DEFAULT '',
    ADD COLUMN local_sync text NOT NULL DEFAULT '',
    ADD COLUMN delivery_phase text NOT NULL DEFAULT '',
    ADD COLUMN delivery_error text NOT NULL DEFAULT '',
    ADD COLUMN delivery_remote text NOT NULL DEFAULT '',
    ADD COLUMN delivery_command text UNIQUE,
    ADD COLUMN delivery_machine text,
    ADD COLUMN delivery_next timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN github_pull bytea,
    ADD COLUMN published_head text NOT NULL DEFAULT '',
    ADD COLUMN remote_head text NOT NULL DEFAULT '',
    ADD COLUMN github_merge_commit text NOT NULL DEFAULT '';

CREATE INDEX project_merges_delivery_due ON project_merges (delivery_next, project_id)
    WHERE state = 'waiting' AND delivery_phase IN ('push', 'open', 'ready', 'check', 'merge', 'sync');
