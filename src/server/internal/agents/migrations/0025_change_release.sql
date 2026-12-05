-- Item X4 of the interactive parity design, first review. A program that reported CLOSING for a
-- change of run mode must release its start by a deadline. Past the deadline, the sweep sends the
-- exact start a stop that keeps its checkout, and it tries again at each later deadline. The
-- deadline belongs to the start that is closing, so a later start of the agent never inherits it.
ALTER TABLE agents
    ADD COLUMN handoff_release_start text,
    ADD COLUMN handoff_release_by timestamptz,
    ADD CONSTRAINT agents_handoff_release CHECK ((handoff_release_start IS NULL) = (handoff_release_by IS NULL));
