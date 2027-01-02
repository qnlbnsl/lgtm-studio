-- The runner groups repairs. The server schedules each group once and
-- keeps the branch and answer until the lead receives the combined report.
CREATE TABLE import_repair_workers (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    manifest text NOT NULL,
    assignment_id text NOT NULL,
    area text NOT NULL,
    worker_id text NOT NULL DEFAULT '',
    branch text NOT NULL DEFAULT '',
    answer text,
    problem text NOT NULL DEFAULT '',
    stopped INTEGER NOT NULL DEFAULT 0 CHECK (stopped IN (0,1)),
    handed_off INTEGER NOT NULL DEFAULT 0 CHECK (handed_off IN (0,1)),
    PRIMARY KEY (project_id, manifest, assignment_id)
) STRICT;
CREATE UNIQUE INDEX import_repair_worker ON import_repair_workers(worker_id) WHERE worker_id<>'';

-- A replaced builder remains an author. The owner can still identify its branch.
CREATE TABLE import_replaced_builders (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    manifest text NOT NULL,
    assignment_id text NOT NULL,
    worker_id text PRIMARY KEY,
    branch text NOT NULL
) STRICT;
