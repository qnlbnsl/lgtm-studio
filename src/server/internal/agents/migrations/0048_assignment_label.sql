-- Keep navigation independent of the worker's opening instructions.
ALTER TABLE agents ADD COLUMN assignment_label text;
ALTER TABLE agents ADD COLUMN assignment_sprint_id text;
