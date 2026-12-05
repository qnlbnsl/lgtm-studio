-- Issue 1999: a prompt that the interactive keeper withheld goes out again at most a fixed number of
-- times (withheldPromptRepeats), so the waiting row counts the repeats instead of marking one.
ALTER TABLE agent_waiting_messages ADD COLUMN repeats smallint NOT NULL DEFAULT 0;
UPDATE agent_waiting_messages SET repeats = 1 WHERE repeat;
ALTER TABLE agent_waiting_messages DROP COLUMN repeat;
