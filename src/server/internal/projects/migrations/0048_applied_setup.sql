-- The Git object of the committed setup that Studio applied to the repository, or empty before that.
ALTER TABLE repository_imports ADD COLUMN setup_object text NOT NULL DEFAULT '';
