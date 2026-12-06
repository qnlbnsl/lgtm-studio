-- The owner decided on 2026-12-06 (issue 1635) that a task has no points and that its complexity,
-- low (1), medium (2) or high (3), is its size and is required. Dropping the column points drops
-- the check of the fields that names it, so the check is made again without it. A task that was
-- added without a complexity was treated as medium, and it is stored so.
ALTER TABLE tasks DROP CONSTRAINT tasks_fields;
ALTER TABLE tasks DROP COLUMN points;
UPDATE tasks SET complexity = 2 WHERE complexity = 0;
ALTER TABLE tasks ADD CONSTRAINT tasks_fields CHECK (
    number > 0 AND last_event_number >= 0
    AND octet_length(title) BETWEEN 1 AND 256
    AND octet_length(brief) BETWEEN 1 AND 16384
    AND kind BETWEEN 1 AND 4
    AND cardinality(files) <= 64
    AND cardinality(depends_on) <= 32
    AND octet_length(done_when) <= 4096
    AND complexity BETWEEN 1 AND 3
    AND (plan_section IS NULL OR octet_length(plan_section) <= 256)
    AND (outcome IS NULL OR outcome BETWEEN 1 AND 3)
    AND octet_length(summary) <= 20480
    AND (commit IS NULL OR commit ~ '^([0-9a-f]{40}|[0-9a-f]{64})$')
    AND cardinality(files_changed) <= 256
    AND octet_length(handoff_note) <= 4096
);
