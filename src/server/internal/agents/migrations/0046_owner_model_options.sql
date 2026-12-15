-- Keep the owner's explicit options separate from the model the harness
-- reports at runtime. Existing owner chats continue to use the default.
ALTER TABLE agents ADD COLUMN owner_model_id text;
ALTER TABLE agents ADD COLUMN owner_effort_id text;
