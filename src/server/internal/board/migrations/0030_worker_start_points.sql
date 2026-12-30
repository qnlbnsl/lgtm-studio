-- A resumed worker must distinguish submitted work from its own edits.
CREATE TABLE worker_start_points (
    agent_id text PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    branch text NOT NULL,
    start_point text NOT NULL
);
