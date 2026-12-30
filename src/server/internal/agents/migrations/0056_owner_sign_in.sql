-- The account that the owner picked for a lead with its harness's own default model. Without it, sign_in_id is
-- only the account of the last start, and another account of the harness can take over.
ALTER TABLE agents ADD COLUMN owner_sign_in_id text;
-- Nothing tells whether the owner picked the account of an earlier lead, so each one keeps its account.
UPDATE agents SET owner_sign_in_id = sign_in_id WHERE owner_harness_default AND sign_in_id IS NOT NULL;
