CREATE TABLE import_review_previews (
    worker_id text NOT NULL REFERENCES import_review_workers(worker_id) ON DELETE CASCADE,
    revision bigint NOT NULL,
    entry text NOT NULL,
    PRIMARY KEY (worker_id, revision, entry)
);
