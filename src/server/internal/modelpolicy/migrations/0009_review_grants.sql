-- A grant now comes only from a request that the owner accepted, for one review and one reviewer.
-- An open grant of the former mechanism has no such request, so it ends here. A used one stays as
-- the history of its start.
DELETE FROM model_policy_grants WHERE consumed_resolution_id IS NULL;
DROP TABLE model_policy_project_intents;
DROP INDEX model_policy_grant_message;
ALTER TABLE model_policy_grants DROP COLUMN thread_agent_id;
ALTER TABLE model_policy_grants DROP COLUMN user_message_item;
ALTER TABLE model_policy_grants DROP COLUMN classification_revision;
-- What the owner allowed. NULL for the history of the former mechanism, which starts nothing.
ALTER TABLE model_policy_grants ADD COLUMN permission text;
