-- Item X4 of the interactive parity design, second review. A change sends its closing start at most
-- three stops. After the deadline of the third, the change errors, and the start stays the agent's
-- start until its release is reported.
ALTER TABLE agents
    ADD COLUMN handoff_release_stops integer NOT NULL DEFAULT 0 CHECK (handoff_release_stops >= 0);
