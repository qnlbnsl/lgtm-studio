-- Why the delivery of a verified import was refused. Empty while the owner still has the first choice.
ALTER TABLE project_stages ADD COLUMN delivery_problem text NOT NULL DEFAULT '';
