-- Issue 134: a message to an idle agent whose account is out of usage waits for the account's
-- reset. usage_held marks such a message: it was never sent, so a resume after a restart carries
-- it without the line of a possible repeat (issue 194).
ALTER TABLE agent_waiting_messages ADD COLUMN usage_held boolean NOT NULL DEFAULT false;
