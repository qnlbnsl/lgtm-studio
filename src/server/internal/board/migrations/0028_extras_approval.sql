-- The saved Extras of an import approve the requirements that lie inside them. The record keeps
-- that the agreement came from there, and not from a decision of its own.
ALTER TABLE project_stages ADD COLUMN agreed_by_extras boolean NOT NULL DEFAULT false;
