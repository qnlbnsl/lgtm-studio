-- A published registry agent may have any number of independently named accounts.
ALTER TABLE sign_ins DROP CONSTRAINT sign_ins_harness_check;
ALTER TABLE sign_ins ADD CONSTRAINT sign_ins_harness_check
    CHECK (harness ~ '^[a-z0-9][a-z0-9_-]{0,127}$');

ALTER TABLE sign_ins
    ADD COLUMN registry_id text NOT NULL DEFAULT '' CHECK (registry_id = '' OR registry_id ~ '^[a-z0-9][a-z0-9_-]{0,127}$'),
    ADD COLUMN sync_session boolean NOT NULL DEFAULT false,
    ADD COLUMN document_revision bigint NOT NULL DEFAULT 0,
    DROP CONSTRAINT antigravity_subscription_has_no_shared_secret,
    ADD CONSTRAINT sign_ins_shared_session CHECK (
        document_revision >= 0 AND (document_revision = 0 OR (kind = 'subscription' AND has_token AND sync_session))
    );

ALTER TABLE sign_in_attempts DROP CONSTRAINT sign_in_attempts_method_check;
ALTER TABLE sign_in_attempts ADD CONSTRAINT sign_in_attempts_method_check
    CHECK (method IN ('terminal', 'existing_folder', 'device_code', 'registry'));

-- Failed sign-ins from older Studio releases can retry using their existing account name.
UPDATE sign_ins AS account
SET sync_session = true,
    registry_id = CASE harness WHEN 'cursor' THEN 'cursor' ELSE harness || '-acp' END
WHERE kind = 'subscription' AND NOT has_token
  AND NOT EXISTS (SELECT FROM sign_in_machines AS m WHERE m.sign_in_id = account.id AND m.has_session);

UPDATE sign_in_attempts AS attempt
SET state = 'cancelled', ended_at = clock_timestamp()
FROM sign_ins AS account
WHERE account.id = attempt.sign_in_id AND account.registry_id <> '' AND attempt.ended_at IS NULL;
