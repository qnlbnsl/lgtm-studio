ALTER TABLE projects ADD COLUMN import_scope_ready int NOT NULL DEFAULT false CHECK (import_scope_ready IN (0,1));
