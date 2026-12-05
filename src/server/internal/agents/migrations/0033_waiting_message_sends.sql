-- Issue 1999 and finding 7 of the review of x8: the server sends a message as a prompt at most three
-- times (messageSendLimit). The waiting row counts the prompts that the server queued for it. Each
-- dispatch, each copy that an automatic resume carries, and each notice that it queues again counts
-- one send. A count above zero says that an earlier prompt may have reached the program.
ALTER TABLE agent_waiting_messages ADD COLUMN sends smallint NOT NULL DEFAULT 0;
UPDATE agent_waiting_messages SET sends = CASE WHEN repeat THEN 2 WHEN dispatched THEN 1 ELSE 0 END;
ALTER TABLE agent_waiting_messages DROP COLUMN repeat;
