ALTER TABLE import_options ADD COLUMN failed_baseline_commit text NOT NULL DEFAULT '';
ALTER TABLE import_options ADD COLUMN baseline_deferred boolean NOT NULL DEFAULT false;
