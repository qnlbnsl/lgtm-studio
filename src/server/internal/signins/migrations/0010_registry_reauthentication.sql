-- A fresh login can replace only the exact session that required authentication.
ALTER TABLE sign_in_attempts ADD COLUMN reauth_revision bigint NOT NULL DEFAULT 0
    CHECK (reauth_revision >= 0 AND (reauth_revision = 0 OR method = 'registry'));
