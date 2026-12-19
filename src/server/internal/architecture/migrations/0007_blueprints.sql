-- Blueprints: a map planned from a specification before its code exists. The parity work of
-- 2026-12-18 follows Floorplan, whose blueprints are drawn from a product requirements document. A
-- blueprint belongs to one repository and is kept apart from its scanned graphs, so it never
-- replaces or mixes into them. Each change keeps the version before it, so that Undo can go back.

-- One version of the blueprint of a repository. It holds the plan that the agent submitted and
-- the server accepted, and the specification it was planned from. It has no scan.
CREATE TABLE architecture_blueprints (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    -- The number of the version among the versions of its repository, from 1.
    seq bigint NOT NULL,
    job_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    -- The specification as the person gave it, and the path it was read from. The path is empty
    -- for pasted text.
    specification text NOT NULL,
    specification_path text NOT NULL DEFAULT '',
    -- The change that the person asked for. Empty for the first version.
    change_request text NOT NULL DEFAULT '',
    -- The encoded ArchitecturePlan.
    plan bytea NOT NULL
);
CREATE UNIQUE INDEX architecture_blueprints_repository ON architecture_blueprints (repository_id, seq);

-- A job that plans a blueprint scans nothing. It carries the specification and the change to its
-- agent. Each statement adds one column, because the local SQLite store accepts one column for each
-- statement.
ALTER TABLE architecture_jobs ADD COLUMN blueprint boolean NOT NULL DEFAULT false;
ALTER TABLE architecture_jobs ADD COLUMN specification text NOT NULL DEFAULT '';
ALTER TABLE architecture_jobs ADD COLUMN specification_path text NOT NULL DEFAULT '';
ALTER TABLE architecture_jobs ADD COLUMN change_request text NOT NULL DEFAULT '';
