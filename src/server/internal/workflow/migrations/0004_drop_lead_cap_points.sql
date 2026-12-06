-- The owner decided on 2026-12-06 (issue 1635) that a lead has no cap of points, so the setting
-- lead_cap_points left the workflow, and the strict loader refuses a body that still names it. This
-- migration removes the key from every stored body, whatever its value, under its field name and
-- under its JSON name leadCapPoints.
--
-- A rewritten body is written in compact JSON, with no space between its tokens, so that it is never
-- longer than the body it replaces less the removed member: a body that was within the limit stays
-- within it. Only a body that spelled a number in a longer form, such as 1e5, could grow; such a body
-- is left as it is when its rewritten text would exceed the limit.
--
-- A kept copy is addressed by the SHA-256 of its body. A rewritten copy is stored under the SHA-256
-- of its new body, and the sprints and the project stages that kept the old copy keep the new one.
-- The Board part runs before this part when the server starts, so its tables exist then; a database
-- without them, such as a test's, has no rows that point at a copy. An override of the workflow is
-- rewritten in place. A body that does not parse as a JSON object is left as it is.
CREATE FUNCTION workflow_compact_json(value jsonb) RETURNS text LANGUAGE plpgsql IMMUTABLE AS $f$
BEGIN
    CASE jsonb_typeof(value)
    WHEN 'object' THEN
        RETURN '{' || coalesce((SELECT string_agg(to_jsonb(e.key)::text || ':' || workflow_compact_json(e.value), ',')
            FROM jsonb_each(value) AS e), '') || '}';
    WHEN 'array' THEN
        RETURN '[' || coalesce((SELECT string_agg(workflow_compact_json(a.value), ',' ORDER BY a.n)
            FROM jsonb_array_elements(value) WITH ORDINALITY AS a(value, n)), '') || ']';
    ELSE
        RETURN value::text;
    END CASE;
END
$f$;

DO $$
DECLARE
    copy record;
    override record;
    parsed jsonb;
    rewritten bytea;
    sum bytea;
BEGIN
    FOR copy IN SELECT sha256, body, kept_at FROM workflow_copies LOOP
        parsed := NULL;
        BEGIN
            parsed := convert_from(copy.body, 'UTF8')::jsonb;
        EXCEPTION WHEN others THEN
            parsed := NULL;
        END;
        IF parsed IS NULL OR jsonb_typeof(parsed) <> 'object' OR jsonb_typeof(parsed -> 'settings') IS DISTINCT FROM 'object'
            OR NOT (parsed -> 'settings' ?| ARRAY['lead_cap_points', 'leadCapPoints']) THEN
            CONTINUE;
        END IF;
        rewritten := convert_to(workflow_compact_json(parsed #- '{settings,lead_cap_points}' #- '{settings,leadCapPoints}'), 'UTF8');
        IF octet_length(rewritten) > 196608 THEN
            CONTINUE;
        END IF;
        sum := sha256(rewritten);
        INSERT INTO workflow_copies (sha256, body, kept_at) VALUES (sum, rewritten, copy.kept_at)
        ON CONFLICT (sha256) DO NOTHING;
        IF to_regclass('sprints') IS NOT NULL THEN
            UPDATE sprints SET workflow_sha256 = sum WHERE workflow_sha256 = copy.sha256;
        END IF;
        IF to_regclass('project_stages') IS NOT NULL THEN
            UPDATE project_stages SET workflow_sha256 = sum WHERE workflow_sha256 = copy.sha256;
        END IF;
        DELETE FROM workflow_copies WHERE sha256 = copy.sha256;
    END LOOP;

    FOR override IN SELECT scope, repository_id, body FROM workflow_overrides LOOP
        parsed := NULL;
        BEGIN
            parsed := convert_from(override.body, 'UTF8')::jsonb;
        EXCEPTION WHEN others THEN
            parsed := NULL;
        END;
        IF parsed IS NULL OR jsonb_typeof(parsed) <> 'object' OR jsonb_typeof(parsed -> 'settings') IS DISTINCT FROM 'object'
            OR NOT (parsed -> 'settings' ?| ARRAY['lead_cap_points', 'leadCapPoints']) THEN
            CONTINUE;
        END IF;
        rewritten := convert_to(workflow_compact_json(parsed #- '{settings,lead_cap_points}' #- '{settings,leadCapPoints}'), 'UTF8');
        IF octet_length(rewritten) > 196608 THEN
            CONTINUE;
        END IF;
        UPDATE workflow_overrides SET body = rewritten
        WHERE scope = override.scope AND repository_id = override.repository_id;
    END LOOP;
END
$$;

DROP FUNCTION workflow_compact_json(jsonb);
