-- The stop intent disappears when the runner releases a start. A later
-- failure of that start must not turn a person's stop into a restart.
ALTER TABLE agents ADD COLUMN owner_stopped_start text;

-- A deadline belongs to one continuous stall.
CREATE TABLE work_recoveries (
    work_key text PRIMARY KEY,
    machine_id text NOT NULL,
    revision integer NOT NULL,
    step integer NOT NULL CHECK (step BETWEEN 0 AND 4),
    due_at timestamptz NOT NULL,
    request_id text UNIQUE
);
CREATE INDEX work_recoveries_machine ON work_recoveries(machine_id);

-- A new claim does not renew the budget of unfinished work.
CREATE TABLE work_recovery_budgets (
    work_id text PRIMARY KEY,
    progress text NOT NULL,
    attempts integer NOT NULL CHECK (attempts BETWEEN 0 AND 3),
    reminder_revision integer NOT NULL DEFAULT 0,
    tried integer NOT NULL,
    reported boolean NOT NULL
);
