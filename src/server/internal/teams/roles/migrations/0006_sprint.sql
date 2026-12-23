-- The sprint whose role text the start carries. A resume without a task reads the same sprint.
ALTER TABLE role_instructions ADD COLUMN sprint_id text NOT NULL DEFAULT '';
