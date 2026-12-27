-- The models for new agents are kept in Models. A model on an account was saved and never used.
ALTER TABLE sign_ins DROP COLUMN default_model_id;
