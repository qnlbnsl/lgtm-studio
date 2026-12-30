-- The stall notice of a project replaced the question to the owner, so a recovery names no request.
DROP TABLE work_recoveries;
CREATE TABLE work_recoveries (
    work_key text PRIMARY KEY,
    machine_id text NOT NULL,
    revision integer NOT NULL,
    step integer NOT NULL CHECK (step BETWEEN 0 AND 4),
    due_at timestamptz NOT NULL
);
CREATE INDEX work_recoveries_machine ON work_recoveries(machine_id);

-- The start that Studio ended because its work was done.
ALTER TABLE agents ADD COLUMN finished_start text;
