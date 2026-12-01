CREATE TABLE folder_holds (
    start_id text PRIMARY KEY CHECK (start_id <> ''),
    folder_id text NOT NULL REFERENCES repository_folders (id) ON DELETE CASCADE,
    agent_id text NOT NULL CHECK (agent_id <> '')
);

CREATE INDEX folder_holds_folder ON folder_holds (folder_id);

-- Projects can also be migrated on its own. On the server the Agents schema precedes Projects.
DO $$
BEGIN
    IF to_regclass('agents') IS NOT NULL THEN
        INSERT INTO folder_holds (start_id, folder_id, agent_id)
        SELECT a.start_id, f.id, a.id
        FROM repository_folders f
        JOIN agents a ON a.id = f.held_by_agent_id AND a.machine_id = f.machine_id
        WHERE a.start_id IS NOT NULL AND a.holds_folder;
    END IF;
END $$;
