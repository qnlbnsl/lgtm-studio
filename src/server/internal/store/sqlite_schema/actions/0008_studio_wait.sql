-- Preserve the jobs, steps and retry links while widening the two unnamed checks.
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(replace(sql,
  'state BETWEEN 1 AND 6', 'state BETWEEN 1 AND 7'),
  'CHECK ("commit" REGEXP', 'CHECK ((state=7 AND "commit"='''') OR "commit" REGEXP')
WHERE type='table' AND name='action_runs';
PRAGMA writable_schema = RESET;
ALTER TABLE action_runs ADD COLUMN studio_event_key text NOT NULL DEFAULT '';
ALTER TABLE action_runs ADD COLUMN studio_retry_at integer NOT NULL DEFAULT 0;
ALTER TABLE studio_deliveries ADD COLUMN retry_at integer NOT NULL DEFAULT 0;
ALTER TABLE studio_deliveries ADD COLUMN attempts integer NOT NULL DEFAULT 0;
CREATE INDEX studio_waiting ON studio_deliveries (subscription_id, retry_at);
CREATE INDEX studio_queued ON action_runs (repository_id, studio_retry_at) WHERE state=1 AND NOT sent AND subscription_id<>'';

CREATE TABLE action_database (
    singleton integer PRIMARY KEY CHECK (singleton=1),
    identity_key text NOT NULL
) STRICT;
