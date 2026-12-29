-- The committed setup that Studio applied to the repository: the Git object of its file, the commit that
-- it came from, and the drawing, the mockups and the guide that it left. All are empty before that.
-- Studio replaces them by itself only while the repository has nothing newer.
ALTER TABLE repository_imports ADD COLUMN setup_object text NOT NULL DEFAULT '';
ALTER TABLE repository_imports ADD COLUMN setup_commit text NOT NULL DEFAULT '';
ALTER TABLE repository_imports ADD COLUMN setup_design bigint NOT NULL DEFAULT 0;
ALTER TABLE repository_imports ADD COLUMN setup_mockups bigint NOT NULL DEFAULT 0;
ALTER TABLE repository_imports ADD COLUMN setup_guide text NOT NULL DEFAULT '';
