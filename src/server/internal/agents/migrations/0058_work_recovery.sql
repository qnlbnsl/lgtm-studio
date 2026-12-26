-- The stop intent disappears when the runner releases a start. A later
-- failure of that start must not turn a person's stop into a restart.
ALTER TABLE agents ADD COLUMN owner_stopped_start text;

-- A task assignment or submission keeps its budget across replacement
-- launches and server restarts. Actions and deadlines commit together.
CREATE TABLE work_recoveries (
    work_key text PRIMARY KEY,
    step integer NOT NULL CHECK (step BETWEEN 0 AND 4),
    due_at timestamptz NOT NULL,
    cause text NOT NULL,
    tried text NOT NULL
);
