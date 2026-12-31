-- Only a start requested through start_worker owes a result to its caller.
-- A later start of the same worker has its own request and queue identity.
CREATE TABLE agent_worker_starts (
    agent_id text PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    start_id text NOT NULL,
    queued_start_id text NOT NULL
);

-- Remember a crash delayed by machine capacity until it starts or the
-- restart window closes, including when no messages wait for delivery.
ALTER TABLE agents ADD COLUMN crash_capacity_start text;
