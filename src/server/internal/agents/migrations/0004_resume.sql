-- The first turn of a start is also the last turn until that start begins a later one.
ALTER TABLE agents ADD COLUMN start_turn bigint NOT NULL DEFAULT 1
    CHECK (start_turn BETWEEN 1 AND last_turn);
