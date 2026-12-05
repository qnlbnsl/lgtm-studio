-- A reservation survives the removal of the repository row. Its project counter survives the
-- removal of any project row. Assignments and counter updates roll back with the inserts.
CREATE TABLE repository_identifiers (
    letters text PRIMARY KEY,
    project_number bigint NOT NULL DEFAULT 0 CHECK (project_number >= 0)
);

ALTER TABLE repositories ADD COLUMN letters text UNIQUE REFERENCES repository_identifiers (letters);
ALTER TABLE projects ADD COLUMN code text, ADD UNIQUE (repository_id, code);

-- The alphabet starts at A and continues from Z to AA.
CREATE FUNCTION identifier_letters(number bigint) RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT AS $$
DECLARE
    result text := '';
BEGIN
    WHILE number > 0 LOOP
        number := number - 1;
        result := chr(65 + (number % 26)::integer) || result;
        number := number / 26;
    END LOOP;
    RETURN result;
END;
$$;

CREATE FUNCTION reserve_repository_letters(repository_name text) RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    words text[];
    original text;
    replacement text;
    first_pair text;
    candidate text;
    suffix bigint := 1;
BEGIN
    -- The old display took ASCII letters and digits after uppercasing the name. Handle Unicode
    -- uppercase mappings that contribute ASCII independently of the database's locale.
    FOR original, replacement IN
        VALUES ('ı', 'I'), ('ſ', 'S'), ('ß', 'SS'), ('ﬀ', 'FF'), ('ﬁ', 'FI'), ('ﬂ', 'FL'),
               ('ﬃ', 'FFI'), ('ﬄ', 'FFL'), ('ﬅ', 'ST'), ('ﬆ', 'ST'), ('ŉ', '-N'), ('ǰ', 'J-'),
               ('ẖ', 'H-'), ('ẗ', 'T-'), ('ẘ', 'W-'), ('ẙ', 'Y-'), ('ẚ', 'A-')
    LOOP
        repository_name := replace(repository_name, original, replacement);
    END LOOP;
    words := regexp_split_to_array(trim(both '-' from regexp_replace(
        upper(repository_name COLLATE "C"), '[^A-Z0-9]+', '-', 'g')), '-');
    first_pair := coalesce(nullif(left(words[1], 1), ''), 'X')
        || coalesce(left(words[2], 1), nullif(substr(words[1], 2, 1), ''), 'X');

    -- Try the natural pair, then pairs with its first character, then every letter pair.
    INSERT INTO repository_identifiers (letters) VALUES (first_pair) ON CONFLICT DO NOTHING;
    IF FOUND THEN
        RETURN first_pair;
    END IF;

    FOR candidate IN
        SELECT pair
        FROM (
            SELECT left(first_pair, 1) || chr(b) AS pair, b AS preference FROM generate_series(65, 90) AS b
            UNION ALL
            SELECT chr(a) || chr(b), a * 100 + b
            FROM generate_series(65, 90) AS a CROSS JOIN generate_series(65, 90) AS b
        ) AS choices
        WHERE NOT EXISTS (SELECT FROM repository_identifiers WHERE letters = choices.pair)
        ORDER BY preference
    LOOP
        INSERT INTO repository_identifiers (letters) VALUES (candidate) ON CONFLICT DO NOTHING;
        IF FOUND THEN
            RETURN candidate;
        END IF;
    END LOOP;

    -- The old display appended A after two-character candidates ran out. Continue with B and
    -- further suffixes if that spelling was also reserved.
    LOOP
        candidate := first_pair || identifier_letters(suffix);
        INSERT INTO repository_identifiers (letters) VALUES (candidate) ON CONFLICT DO NOTHING;
        IF FOUND THEN
            RETURN candidate;
        END IF;
        suffix := suffix + 1;
    END LOOP;
END;
$$;

CREATE FUNCTION next_project_code(repository text) RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    number bigint;
BEGIN
    UPDATE repository_identifiers
    SET project_number = project_number + 1
    WHERE letters = (SELECT r.letters FROM repositories r WHERE r.id = repository)
    RETURNING project_number - 1 INTO number;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'The project repository does not exist.' USING ERRCODE = '23503';
    END IF;
    RETURN identifier_letters(number / 99 + 1) || lpad((number % 99 + 1)::text, 2, '0');
END;
$$;

-- Existing rows have no assignment history. Their saved identifiers give a repeatable order.
DO $$
DECLARE
    repository record;
    project record;
BEGIN
    FOR repository IN SELECT id, name FROM repositories ORDER BY id COLLATE "C" LOOP
        UPDATE repositories SET letters = reserve_repository_letters(repository.name) WHERE id = repository.id;
    END LOOP;
    FOR project IN SELECT id, repository_id FROM projects ORDER BY id COLLATE "C" LOOP
        UPDATE projects SET code = next_project_code(project.repository_id) WHERE id = project.id;
    END LOOP;
END;
$$;

ALTER TABLE repositories ALTER COLUMN letters SET NOT NULL;
ALTER TABLE projects ALTER COLUMN code SET NOT NULL;

CREATE FUNCTION assign_repository_letters() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.letters := reserve_repository_letters(NEW.name);
    ELSIF NEW.letters IS DISTINCT FROM OLD.letters THEN
        RAISE EXCEPTION 'Repository letters are permanent.' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER repository_letters
BEFORE INSERT OR UPDATE OF letters ON repositories
FOR EACH ROW EXECUTE FUNCTION assign_repository_letters();

CREATE FUNCTION assign_project_code() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.code := next_project_code(NEW.repository_id);
    ELSIF (NEW.repository_id, NEW.code) IS DISTINCT FROM (OLD.repository_id, OLD.code) THEN
        RAISE EXCEPTION 'A project code and its repository are permanent.' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER project_code
BEFORE INSERT OR UPDATE OF repository_id, code ON projects
FOR EACH ROW EXECUTE FUNCTION assign_project_code();
