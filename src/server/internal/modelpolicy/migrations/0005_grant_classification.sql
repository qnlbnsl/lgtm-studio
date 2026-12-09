-- A grant cannot transfer to changed task boundaries.
-- Older unused task grants lack this binding and require fresh user authority.
ALTER TABLE model_policy_grants ADD COLUMN classification_revision bigint NOT NULL DEFAULT 0;
