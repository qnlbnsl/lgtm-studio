-- The account that the owner picked for a lead with its harness's own default model. Without it, sign_in_id is
-- only the account of the last start, and another account of the harness can take over.
ALTER TABLE agents ADD COLUMN owner_sign_in_id text;
