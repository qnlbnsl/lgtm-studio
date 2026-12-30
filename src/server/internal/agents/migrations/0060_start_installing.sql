-- The development tool that a start waits for, and the time of the last report about it. The time limit
-- of the start counts from that report. A start that never waited for a tool has neither.
ALTER TABLE agents ADD COLUMN start_installing_tool text;
ALTER TABLE agents ADD COLUMN start_installing_at timestamptz;
