-- The owner goes on without the result of this part of the discovery.
ALTER TABLE import_discovery ADD COLUMN waived boolean NOT NULL DEFAULT false;
-- The decision belongs to the commit that the part was about.
ALTER TABLE import_discovery ADD COLUMN waived_commit text NOT NULL DEFAULT '';
