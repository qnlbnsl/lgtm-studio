-- Bind reviews and board acceptance to the candidate that was checked.
ALTER TABLE review_rounds ADD COLUMN candidate_sha256 bytea;
ALTER TABLE sprints ADD COLUMN accepted_sha256 bytea;
ALTER TABLE sprints ADD COLUMN acceptance_result text;
ALTER TABLE tasks ADD COLUMN acceptance_result text;
ALTER TABLE import_reviews ADD COLUMN scope_sha256 bytea;
