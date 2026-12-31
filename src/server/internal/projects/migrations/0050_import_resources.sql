-- Retire the fixed count, preserving every scope and permission.
UPDATE projects SET import_extras = (import_extras::jsonb - 'agents')::text
WHERE import_extras <> '' AND import_extras LIKE '%"agents"%';
