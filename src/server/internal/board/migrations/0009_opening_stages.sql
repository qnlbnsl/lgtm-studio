-- Issue 1894: the phase in which the opening turn of a project lead's first start counts. The row
-- is written when the start is queued, so the usage of that turn is booked to the phase whose steps
-- the lead read in its first input, also when the project moves before the start reports.
CREATE TABLE opening_stages (
    start_id text PRIMARY KEY,
    agent_id text NOT NULL,
    turn bigint NOT NULL,
    phase_id text NOT NULL,
    CONSTRAINT opening_stages_fields CHECK (octet_length(phase_id) BETWEEN 1 AND 64 AND turn > 0)
);
