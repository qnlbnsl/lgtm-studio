-- Stage 2, part 9, sprint B: the owner's agent limit of a machine, 1 to 64. Absent means the
-- machine's own limit from its facts.
ALTER TABLE machines
    ADD COLUMN owner_agent_limit integer CHECK (owner_agent_limit BETWEEN 1 AND 64);
