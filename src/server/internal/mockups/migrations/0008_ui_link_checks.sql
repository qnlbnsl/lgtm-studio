-- Keep the last click results for the check detail and reuse only successful matches.
ALTER TABLE ui_items ADD COLUMN link_checks BYTEA;
