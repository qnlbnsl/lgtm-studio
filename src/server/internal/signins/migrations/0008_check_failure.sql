ALTER TABLE sign_in_machines ADD COLUMN check_failure integer NOT NULL DEFAULT 0 CHECK (check_failure BETWEEN 0 AND 4);
ALTER TABLE sign_in_machines ADD COLUMN description_revision bigint NOT NULL DEFAULT 0 CHECK (description_revision >= 0);
ALTER TABLE sign_in_machines ADD COLUMN registry_check_id text;
