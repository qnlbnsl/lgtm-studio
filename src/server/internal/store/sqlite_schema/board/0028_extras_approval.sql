ALTER TABLE project_stages ADD COLUMN agreed_by_extras INT NOT NULL DEFAULT false CHECK (agreed_by_extras IN (0, 1));
ALTER TABLE end_result_statements ADD COLUMN scope TEXT NOT NULL DEFAULT '';
