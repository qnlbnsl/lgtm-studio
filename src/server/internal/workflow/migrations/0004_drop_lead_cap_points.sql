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
-- A kept copy also gets the steps of this change for each phase that it kept unedited from the
-- shipped workflow: the sizing step of 2 Design and teams and the two moves "Assign subitems" of
-- 5 Build. A phase counts as the shipped one when its identifier is design or build and its steps are
-- exactly, character for character, the steps of that phase in the shipped workflow at revision
-- 04a905fa, the last before the decision. A phase whose steps differ in any character was edited, and
-- it keeps its own steps; the other phases of a copy are not compared. The new steps are longer, so a
-- copy that they would take over the limit of a body keeps its steps and only loses the cap. An
-- override is the owner's own file and keeps its steps.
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
    -- The steps of the phases that this change edited, as shipped at revision 04a905fa.
    shipped_before constant jsonb := $steps${
    "design": "Change approved -> Screens change?\nScreens change? -> Mockups made: yes: make mockups from the agreed page\nMockups made -> Mockups read: Open mockups [OWNER]\nMockups read -> Tests on?\nScreens change? -> Tests on?: no\nTests on? -> Valid checkpoint?: yes: LGTM Studio looks for full-run report\nValid checkpoint? -> Code read: yes: read page and code\nValid checkpoint? -> Full run passes?: no: full run\nFull run passes? -> Fix sprint added: no: add a fix sprint\nCode read -> Findings reconciled: Orchestrator reconciles\nFindings reconciled -> Split by domain: Split into database, server, mobile\nSplit by domain -> Sized in points: Size; split what's over a lead's cap\nSized in points -> Teams decided: Decide sprints, how many teams [OWNER IF NEEDED]\nTeams decided -> Tests on?\nTests on? -> User-flow tests written: yes: write from page, and from mockups when they exist\nUser-flow tests written -> Teams started: List teams in LGTM Studio, send each its plan\nTeams started -> 3 Plan\nTests on? -> Code read: no\nFix sprint added -> Code read: it runs first\nFull run passes? -> Code read: yes\nTests on? -> Teams started: no\n",
    "build": "Plans agreed -> Tests on?\nTests on? -> All teams merged: no: build without tests\nAll teams merged -> 5 Verify\nTests on? -> Plans read: yes: read the plans\nPlans read -> Subitems assigned: Assign up to its cap\nSubitems assigned -> Configs built: Script builds configs\nConfigs built -> Subitems building: Start builders, send configs\nSubitems building -> Subitems built: Build subitems\nSubitems building -> 3 Plan: plan wrong\nSubitems built -> Passing report?: LGTM Studio merge looks up commit\nPassing report? -> Temp merge made: yes: temp merge; lead fixes conflicts\nTemp merge made -> All pass?: Run all merged workers' tests\nAll pass? -> Subitems merged: yes: lead's branch moves\nSubitems merged -> More subitems?\nMore subitems? -> Subitems assigned: yes: assign next\nMore subitems? -> All teams merged: no: orchestrator merges teams\nAll teams merged -> 5 Verify\nPassing report? -> Subitems building: no: run the check\nAll pass? -> Subitems building: no: drop temp, tell newest worker\n\nBlock: Build subitems\nBuilding -> Tests and stubs written: Write stubs, tests: unit, integration, behavior\nTests and stubs written -> Fail on the assertion?: Script runs them\nFail on the assertion? -> Tests match the page?: yes: check tests against page\nTests match the page? -> Tests approved: yes\nTests approved -> Code written: Write code, edit old work, narrow runs [OWNER IF NEEDED]\nCode written -> Code committed: Commit; tell build lead: done\nCode committed -> Checks pass?: Build lead calls lgtm check; test runner runs builder's config\nChecks pass? -> Risky tests?: yes: script finds risky labels\nRisky tests? -> Code broken on temp: yes: break it on a temp branch\nCode broken on temp -> Tests go red?: Script runs risky tests\nTests go red? -> Subitem built: yes\nChecks pass? -> Type of failure?: no: report to builder, notice to lead\nType of failure? -> 3 Plan: plan: tell lead\nFail on the assertion? -> Building: no: fix the test\nTests match the page? -> Building: no: rewrite\nTests go red? -> Building: no: tests too weak\nRisky tests? -> Subitem built: no\nType of failure? -> Building: test: tell lead\nType of failure? -> Tests approved: code: tell lead\n\nBlock: Build without tests\nTests off -> Plans read: Read the plans\nPlans read -> Subitems assigned: Assign up to its cap\nSubitems assigned -> Code written: Write code\nCode written -> Agent review on?\nAgent review on? -> Subitems merged: no: merge, fix conflicts\nAgent review on? -> Looks good?: yes: review the code\nSubitems merged -> More subitems?\nMore subitems? -> All teams merged: no: orchestrator merges teams\nLooks good? -> Subitems merged: yes: merge\nLooks good? -> Code written: no: fix\nMore subitems? -> Subitems assigned: yes: assign next\n\nBlock: Fix team\nFailure report -> Report read: Read the report\nReport read -> Fix team started: Set up a fix team\nFix team started -> Fixes built: Build subitems\nFixes built -> Passing report?: LGTM Studio merge: looks up commit\nPassing report? -> 5 Verify: yes: merge\nPassing report? -> Fix team started: no: run the check\n"
}$steps$::jsonb;
    -- The steps of the same phases as this change ships them.
    shipped_now constant jsonb := $steps${
    "design": "Change approved -> Screens change?\nScreens change? -> Mockups made: yes: make mockups from the agreed page\nMockups made -> Mockups read: Open mockups [OWNER]\nMockups read -> Tests on?\nScreens change? -> Tests on?: no\nTests on? -> Valid checkpoint?: yes: LGTM Studio looks for full-run report\nValid checkpoint? -> Code read: yes: read page and code\nValid checkpoint? -> Full run passes?: no: full run\nFull run passes? -> Fix sprint added: no: add a fix sprint\nCode read -> Findings reconciled: Orchestrator reconciles\nFindings reconciled -> Split by domain: Split into database, server, mobile\nSplit by domain -> Sized low, medium or high: Size each unit low, medium or high; split what is high where it can be split\n  Low: One file or a mechanical change, such as a rename, a setting, a text or a small fix with a plain cause; its check is clear; no design choice.\n  Medium: A few files that follow an existing pattern; tests exist or are easy to add; the approach is known.\n  High: Many files or a boundary between parts, such as a server, a client and a website; an unknown cause; a new design; anything that touches money, sign-in, the deletion of data or concurrency.\n  When unsure, choose one level up.\n  Before you rate a unit high, try to split it into medium units with their own checks.\nSized low, medium or high -> Teams decided: Decide sprints, how many teams [OWNER IF NEEDED]\nTeams decided -> Tests on?\nTests on? -> User-flow tests written: yes: write from page, and from mockups when they exist\nUser-flow tests written -> Teams started: List teams in LGTM Studio, send each its plan\nTeams started -> 3 Plan\nTests on? -> Code read: no\nFix sprint added -> Code read: it runs first\nFull run passes? -> Code read: yes\nTests on? -> Teams started: no\n",
    "build": "Plans agreed -> Tests on?\nTests on? -> All teams merged: no: build without tests\nAll teams merged -> 5 Verify\nTests on? -> Plans read: yes: read the plans\nPlans read -> Subitems assigned: Assign subitems\nSubitems assigned -> Configs built: Script builds configs\nConfigs built -> Subitems building: Start builders, send configs\nSubitems building -> Subitems built: Build subitems\nSubitems building -> 3 Plan: plan wrong\nSubitems built -> Passing report?: LGTM Studio merge looks up commit\nPassing report? -> Temp merge made: yes: temp merge; lead fixes conflicts\nTemp merge made -> All pass?: Run all merged workers' tests\nAll pass? -> Subitems merged: yes: lead's branch moves\nSubitems merged -> More subitems?\nMore subitems? -> Subitems assigned: yes: assign next\nMore subitems? -> All teams merged: no: orchestrator merges teams\nAll teams merged -> 5 Verify\nPassing report? -> Subitems building: no: run the check\nAll pass? -> Subitems building: no: drop temp, tell newest worker\n\nBlock: Build subitems\nBuilding -> Tests and stubs written: Write stubs, tests: unit, integration, behavior\nTests and stubs written -> Fail on the assertion?: Script runs them\nFail on the assertion? -> Tests match the page?: yes: check tests against page\nTests match the page? -> Tests approved: yes\nTests approved -> Code written: Write code, edit old work, narrow runs [OWNER IF NEEDED]\nCode written -> Code committed: Commit; tell build lead: done\nCode committed -> Checks pass?: Build lead calls lgtm check; test runner runs builder's config\nChecks pass? -> Risky tests?: yes: script finds risky labels\nRisky tests? -> Code broken on temp: yes: break it on a temp branch\nCode broken on temp -> Tests go red?: Script runs risky tests\nTests go red? -> Subitem built: yes\nChecks pass? -> Type of failure?: no: report to builder, notice to lead\nType of failure? -> 3 Plan: plan: tell lead\nFail on the assertion? -> Building: no: fix the test\nTests match the page? -> Building: no: rewrite\nTests go red? -> Building: no: tests too weak\nRisky tests? -> Subitem built: no\nType of failure? -> Building: test: tell lead\nType of failure? -> Tests approved: code: tell lead\n\nBlock: Build without tests\nTests off -> Plans read: Read the plans\nPlans read -> Subitems assigned: Assign subitems\nSubitems assigned -> Code written: Write code\nCode written -> Agent review on?\nAgent review on? -> Subitems merged: no: merge, fix conflicts\nAgent review on? -> Looks good?: yes: review the code\nSubitems merged -> More subitems?\nMore subitems? -> All teams merged: no: orchestrator merges teams\nLooks good? -> Subitems merged: yes: merge\nLooks good? -> Code written: no: fix\nMore subitems? -> Subitems assigned: yes: assign next\n\nBlock: Fix team\nFailure report -> Report read: Read the report\nReport read -> Fix team started: Set up a fix team\nFix team started -> Fixes built: Build subitems\nFixes built -> Passing report?: LGTM Studio merge: looks up commit\nPassing report? -> 5 Verify: yes: merge\nPassing report? -> Fix team started: no: run the check\n"
}$steps$::jsonb;
    copy record;
    override record;
    parsed jsonb;
    changed jsonb;
    phases jsonb;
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
        IF parsed IS NULL OR jsonb_typeof(parsed) <> 'object' THEN
            CONTINUE;
        END IF;
        changed := parsed;
        IF jsonb_typeof(parsed -> 'settings') = 'object' THEN
            changed := parsed #- '{settings,lead_cap_points}' #- '{settings,leadCapPoints}';
        END IF;
        IF jsonb_typeof(changed -> 'phases') = 'array' AND jsonb_array_length(changed -> 'phases') > 0 THEN
            SELECT jsonb_agg(CASE
                    WHEN jsonb_typeof(p.value) = 'object' AND shipped_before -> (p.value ->> 'id') IS NOT NULL
                        AND p.value -> 'steps' = shipped_before -> (p.value ->> 'id')
                    THEN jsonb_set(p.value, '{steps}', shipped_now -> (p.value ->> 'id'))
                    ELSE p.value END ORDER BY p.n)
            INTO phases
            FROM jsonb_array_elements(changed -> 'phases') WITH ORDINALITY AS p(value, n);
            changed := jsonb_set(changed, '{phases}', phases);
        END IF;
        IF changed = parsed THEN
            CONTINUE;
        END IF;
        rewritten := convert_to(workflow_compact_json(changed), 'UTF8');
        IF octet_length(rewritten) > 196608 AND jsonb_typeof(parsed -> 'settings') = 'object' THEN
            -- The longer steps of this change do not fit; the copy keeps its steps and loses the cap.
            changed := parsed #- '{settings,lead_cap_points}' #- '{settings,leadCapPoints}';
            rewritten := convert_to(workflow_compact_json(changed), 'UTF8');
        END IF;
        IF changed = parsed OR octet_length(rewritten) > 196608 THEN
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
