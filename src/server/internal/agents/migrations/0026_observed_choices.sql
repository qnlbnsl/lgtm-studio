-- The interactive parity design of 2026-12-04, rule 20, with the decision of 2026-12-04: the model
-- and the effort that the keeper reads back from the terminal of an interactive agent are
-- observations of one start. They stand beside the chosen values, which every start carries, and
-- a start of the agent clears them when it is confirmed.
ALTER TABLE agents
    ADD COLUMN observed_model_id text CHECK (octet_length(observed_model_id) BETWEEN 1 AND 128),
    ADD COLUMN observed_effort_id text CHECK (octet_length(observed_effort_id) BETWEEN 1 AND 128);
