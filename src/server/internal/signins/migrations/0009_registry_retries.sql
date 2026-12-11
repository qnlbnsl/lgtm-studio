ALTER TABLE sign_in_machines DROP CONSTRAINT sign_in_machines_check_failure_check;
ALTER TABLE sign_in_machines ADD CHECK (check_failure BETWEEN 0 AND 8);
ALTER TABLE sign_in_machines
    ADD COLUMN retry_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN retry_count integer NOT NULL DEFAULT 0,
    ADD COLUMN retry_after timestamptz;
