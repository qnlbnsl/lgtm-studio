-- GitHub's identifier of each signing key that the server registered or found on the person's
-- account, so that signing out and removing a machine can delete the key with
-- DELETE /user/ssh_signing_keys/{id}. Issue 2096.
ALTER TABLE github_signing_keys
    ADD COLUMN github_key_id bigint CHECK (github_key_id > 0),
    ADD CONSTRAINT github_signing_keys_identified CHECK (github_key_id IS NULL OR registered_at IS NOT NULL);
