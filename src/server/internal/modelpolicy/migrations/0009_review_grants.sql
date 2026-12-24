-- A grant now comes only from a request that the owner accepted, for one review.
DROP TABLE model_policy_project_intents;
DROP INDEX model_policy_grant_message;
ALTER TABLE model_policy_grants DROP COLUMN thread_agent_id;
ALTER TABLE model_policy_grants DROP COLUMN user_message_item;
