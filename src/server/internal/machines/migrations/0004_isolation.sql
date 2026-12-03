-- Stage 2, part 12: the last reported probe of the machine's sandbox. isolation holds the link's
-- Isolation message without the private network of sprint B, and isolation_at is the time of the
-- event that carried it. Both are absent until the machine reported a probe.
ALTER TABLE machines ADD COLUMN isolation bytea, ADD COLUMN isolation_at timestamptz;
ALTER TABLE machines ADD CONSTRAINT machines_isolation_together CHECK ((isolation IS NULL) = (isolation_at IS NULL));
