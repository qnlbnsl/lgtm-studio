-- Sprint 7: a lead hears of its workers without asking.
-- The turn in which the sweep last noticed that a working worker stored no output for the stall's
-- time. The lead hears of a stall once in each turn.
ALTER TABLE agents ADD COLUMN stalled_turn bigint;
ALTER TABLE agents ADD CONSTRAINT agents_stalled_turn CHECK (
    stalled_turn IS NULL OR stalled_turn BETWEEN 1 AND last_turn
);

-- A notice about a worker that its lead cannot receive yet, because the lead starts, stops, has
-- ended, has eight messages waiting, or its machine is away. Notices leave in the order of id.
CREATE TABLE agent_waiting_notices (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_id text NOT NULL,
    lead_id text NOT NULL REFERENCES agents (id),
    worker_id text NOT NULL REFERENCES agents (id),
    text text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    CONSTRAINT agent_waiting_notices_text CHECK (octet_length(text) BETWEEN 1 AND 32768)
);

CREATE INDEX agent_waiting_notices_lead ON agent_waiting_notices (lead_id, id);
CREATE INDEX agent_waiting_notices_machine ON agent_waiting_notices (machine_id, id);
