-- Only the reviewer assigned to the current submission may return a verdict.
CREATE TABLE import_reviews (
    sprint_id text PRIMARY KEY REFERENCES sprints(id) ON DELETE CASCADE,
    worker_id text NOT NULL UNIQUE,
    submission integer NOT NULL,
    FOREIGN KEY (sprint_id, submission) REFERENCES sprint_outputs(sprint_id, number) ON DELETE CASCADE
);
