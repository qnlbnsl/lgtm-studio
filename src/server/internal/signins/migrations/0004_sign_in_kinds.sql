ALTER TABLE sign_ins
    ADD COLUMN kind text NOT NULL DEFAULT 'subscription' CHECK (kind IN ('subscription', 'key', 'platform')),
    ADD COLUMN platform text,
    ADD CONSTRAINT sign_ins_platform_kind CHECK (
        (kind = 'platform' AND platform IS NOT NULL AND platform IN ('bedrock', 'vertex', 'foundry')) OR
        (kind <> 'platform' AND platform IS NULL)
    );
