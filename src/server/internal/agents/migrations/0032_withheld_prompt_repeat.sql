-- Issue 1913, part A, finding 4 of the second review: a prompt that the interactive keeper reports
-- as withheld was sent and may still be in the program, so it waits again and its next prompt
-- begins with the line of a possible repeat.
ALTER TABLE agent_waiting_messages ADD COLUMN repeat boolean NOT NULL DEFAULT false;
