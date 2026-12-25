-- The owner goes on without the result of this part of the discovery.
ALTER TABLE import_discovery ADD COLUMN waived INT NOT NULL DEFAULT false CHECK (waived IN (0, 1));
