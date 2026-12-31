-- The last step of the discovery, which the lead does after every part is settled.
ALTER TABLE projects ADD COLUMN import_finalized INT NOT NULL DEFAULT false CHECK (import_finalized IN (0, 1));
-- An import whose discovery is settled already passed this step.
UPDATE projects SET import_finalized=true WHERE kind='import' AND NOT EXISTS (SELECT 1 FROM import_discovery d
 WHERE d.project_id=projects.id AND NOT (d.waived OR d.state='reused' OR d.state=CASE WHEN d.part='architecture' THEN 'mapped' ELSE 'reported' END));
