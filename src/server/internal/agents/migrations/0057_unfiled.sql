-- A settled cancellation command loses its payload. Remember the exact turn
-- even when Studio also refused a permission during that turn.
ALTER TABLE agents ADD COLUMN cancel_requested_turn bigint;

-- A new claim of the same task gets a fresh reminder, even for the same worker.
CREATE TABLE task_filing_reminders (
    task_id text NOT NULL,
    event_number integer NOT NULL,
    reminder_turn bigint NOT NULL,
    notified boolean NOT NULL DEFAULT false,
    PRIMARY KEY (task_id, event_number)
);
