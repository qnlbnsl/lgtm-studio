-- The text of each role that a sprint was planned with. Every start for the sprint reads it, so an
-- edit of a role reaches only the sprints that are planned after it.
CREATE TABLE sprint_role_texts (
    sprint_id text NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    role integer NOT NULL,
    text text NOT NULL,
    PRIMARY KEY (sprint_id, role)
);
