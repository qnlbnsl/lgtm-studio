-- A stall was a question until now. Saved settings with questions on have the event of a stalled project on
-- too, until a person saves the settings the next time.
ALTER TABLE notification_settings ADD COLUMN stalls_follow_questions boolean NOT NULL DEFAULT false;
UPDATE notification_settings SET stalls_follow_questions = true WHERE settings IS NOT NULL;
