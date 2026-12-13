-- A waiting answer keeps its item number when the conversation resumes.
-- Its turn can run after a higher-numbered opening turn, as with Send now.
-- The unnamed check in 0004_resume has the generated name agents_check.
ALTER TABLE agents DROP CONSTRAINT agents_check;
ALTER TABLE agents ADD CONSTRAINT agents_start_turn_check
    CHECK (start_turn BETWEEN 1 AND last_item_number);

-- A queued item can wait for usage to reset before opening a turn.
ALTER TABLE thread_items ADD COLUMN turn_opened_at timestamptz;
