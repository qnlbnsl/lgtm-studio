-- The schema holds three rules that only the code held before.
-- A join token makes one machine.
CREATE UNIQUE INDEX machines_one_per_token ON machines (token_id);
-- Every approved machine has a name.
ALTER TABLE machines ADD CONSTRAINT machines_approved_name_set CHECK (approval <> 'approved' OR name <> '');
-- The use time, the used key and the machine of a used token are set together.
ALTER TABLE client_join_tokens ADD CONSTRAINT client_join_tokens_use_together CHECK (
    (used_at IS NULL) = (used_key IS NULL) AND (used_key IS NULL) = (used_by IS NULL));
