-- The owner decided on 2026-12-06 (issue 1635) that work is sized low, medium or high and that a
-- lead has no cap of points, so the project's own value of that cap goes.
ALTER TABLE projects DROP COLUMN lead_cap_points;
