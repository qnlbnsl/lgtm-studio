-- A message that did not reach its agent keeps the reason, so the thread shows it at the message.
ALTER TABLE thread_items ADD COLUMN undelivered_reason integer NOT NULL DEFAULT 0;
