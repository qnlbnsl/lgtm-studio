-- The owner goes on without the result of this part of the discovery.
ALTER TABLE import_discovery ADD COLUMN waived boolean NOT NULL DEFAULT false;
