ALTER TABLE sign_ins
    ADD COLUMN kind text NOT NULL DEFAULT 'subscription' CHECK (kind IN ('subscription', 'key', 'platform')),
    ADD COLUMN platform text,
    ADD CONSTRAINT sign_ins_platform_kind CHECK (
        (kind = 'platform' AND platform IS NOT NULL AND platform IN ('bedrock', 'vertex', 'foundry')) OR
        (kind <> 'platform' AND platform IS NULL)
    );

-- An Antigravity subscription can only hold machine sessions.
ALTER TABLE sign_ins
    ADD CONSTRAINT antigravity_subscription_has_no_shared_secret
    CHECK (harness <> 'antigravity' OR kind <> 'subscription' OR NOT has_token);

-- Accounts on the same machine may advertise different model choices.
ALTER TABLE sign_in_machines ADD COLUMN harness_description bytea;
