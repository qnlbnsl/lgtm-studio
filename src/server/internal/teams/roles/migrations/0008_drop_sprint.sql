-- The assignment of an agent keeps its prompt since 2026-12-24.
ALTER TABLE role_instructions DROP COLUMN sprint_id;
ALTER TABLE role_instructions DROP COLUMN role_text;
