-- The composed role instructions of each agent's latest start. GetStartInstructions reads the
-- text of the start that the call names; Link checks it against the hash of the start's command.
-- The role of the latest start is kept for a resume, which composes the same role again.
CREATE TABLE role_instructions (
    agent_id text PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    machine_id text NOT NULL,
    start_id text NOT NULL CHECK (start_id <> ''),
    role integer NOT NULL CHECK (role BETWEEN 1 AND 4),
    text text NOT NULL CHECK (octet_length(text) <= 32768)
);
