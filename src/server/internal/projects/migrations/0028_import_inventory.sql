-- A checked scan belongs to one folder and then to one survey. It records
-- missing assets, never repository content or a decision inferred from prose.
CREATE TABLE import_inventory (
    folder_id text PRIMARY KEY REFERENCES repository_folders(id) ON DELETE CASCADE,
    source_agent text UNIQUE,
    need_design boolean NOT NULL,
    need_screens boolean NOT NULL,
    interface_choice text NOT NULL DEFAULT '' CHECK (interface_choice IN ('','include','skip'))
);
