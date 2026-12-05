ALTER TABLE projects ADD COLUMN removed_machine_name text;
CREATE INDEX projects_machine ON projects (machine_id) WHERE NOT deleted;

-- The registry deletes the machine before the project cleanup runs.
CREATE FUNCTION projects_keep_removed_machine_name() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE projects SET removed_machine_name = OLD.name
    WHERE machine_id = OLD.id AND NOT deleted;
    RETURN OLD;
END;
$$;

-- Schema tests also migrate Projects without the Machines part.
DO $$
BEGIN
    IF to_regclass('machines') IS NOT NULL THEN
        CREATE TRIGGER projects_keep_removed_machine_name AFTER DELETE ON machines
        FOR EACH ROW WHEN (OLD.name <> '') EXECUTE FUNCTION projects_keep_removed_machine_name();
    END IF;
END;
$$;
