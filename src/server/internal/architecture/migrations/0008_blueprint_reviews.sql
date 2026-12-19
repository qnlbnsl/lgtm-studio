-- Design reviews of blueprints, from the parity work of 2026-12-18. The dedicated agent reviews one
-- version of a blueprint and its specification, and answers with findings tied to planned parts. A
-- review is kept apart from the scanned graphs and from the versions of the blueprint.

-- One saved review. It names the version of the blueprint that it read, by its identifier and its
-- number, with no foreign key: Undo removes a version, and a review of it stays readable as stale.
CREATE TABLE architecture_blueprint_reviews (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    -- The number of the review among the reviews of its repository, from 1.
    seq bigint NOT NULL,
    job_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    blueprint_id text NOT NULL,
    blueprint_version bigint NOT NULL,
    -- The encoded ArchitectureReviewDraft that the server accepted, with the item identifiers of
    -- the cards and the names of the parts.
    review bytea NOT NULL
);
CREATE UNIQUE INDEX architecture_blueprint_reviews_repository ON architecture_blueprint_reviews (repository_id, seq);

-- A job that reviews a blueprint is also a blueprint job, because it scans nothing. It names the
-- version that it reviews. Each statement adds one column, because the local SQLite store accepts
-- one column for each statement.
ALTER TABLE architecture_jobs ADD COLUMN review boolean NOT NULL DEFAULT false;
ALTER TABLE architecture_jobs ADD COLUMN review_blueprint_id text NOT NULL DEFAULT '';
