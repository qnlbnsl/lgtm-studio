-- The internal project that holds a repository's agent has the code ZZZ, and it uses up no code of
-- the sequence, so the first project that the owner creates in a repository is A01 (issue 1627,
-- the owner's decision of 2026-12-06). A repository keeps one internal project that is not archived,
-- and the archived ones of removed machines keep the same code, so the code is unique only among
-- the other projects. The sequence never makes ZZZ, because its codes end in two digits. Existing
-- internal projects take ZZZ, and no other code changes.
ALTER TABLE projects DROP CONSTRAINT projects_repository_id_code_key;
CREATE UNIQUE INDEX projects_repository_code ON projects (repository_id, code)
    WHERE kind IS DISTINCT FROM 'repository';

CREATE OR REPLACE FUNCTION assign_project_code() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.kind = 'repository' THEN
            NEW.code := 'ZZZ';
        ELSE
            NEW.code := next_project_code(NEW.repository_id);
        END IF;
    ELSIF (NEW.repository_id, NEW.code) IS DISTINCT FROM (OLD.repository_id, OLD.code) THEN
        RAISE EXCEPTION 'A project code and its repository are permanent.' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

-- A code is permanent for the owner's writes, so the trigger stands aside for this one change.
ALTER TABLE projects DISABLE TRIGGER project_code;
UPDATE projects SET code = 'ZZZ' WHERE kind = 'repository';
ALTER TABLE projects ENABLE TRIGGER project_code;
