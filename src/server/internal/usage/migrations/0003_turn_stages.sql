-- The workflow stage of each agent's open turn, stage 1, part 4. The Agents part reports each turn
-- that it opens, and the stage at that moment is kept until the turn's end is recorded in
-- usage_turns. An agent has at most one open turn, so a newer turn replaces the row.
CREATE TABLE usage_open_turns (
    agent_id text PRIMARY KEY,
    start_id text NOT NULL,
    turn bigint NOT NULL CHECK (turn > 0),
    -- The workflow stage when the turn began, or empty for a turn outside a known stage.
    stage_key text NOT NULL CHECK (octet_length(stage_key) <= 64)
);
