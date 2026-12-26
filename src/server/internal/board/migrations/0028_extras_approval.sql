-- The saved Extras of an import approve the requirements that lie inside them. The record keeps
-- that the agreement came from there, and not from a decision of its own.
ALTER TABLE project_stages ADD COLUMN agreed_by_extras boolean NOT NULL DEFAULT false;

-- What a statement of an import covers, as the import lead declared it. Empty without a declaration.
ALTER TABLE end_result_statements ADD COLUMN scope text NOT NULL DEFAULT '';
