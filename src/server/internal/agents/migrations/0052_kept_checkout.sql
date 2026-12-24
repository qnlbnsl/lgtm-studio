-- A stop that must leave the agent's checkout keeps that decision for every later attempt.
ALTER TABLE agent_stop_intents ADD COLUMN keep_checkout boolean NOT NULL DEFAULT false;
