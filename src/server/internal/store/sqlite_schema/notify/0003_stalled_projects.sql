-- Keep the notifications and their attempts while the check admits the event of a stalled project.
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(sql, 'event BETWEEN 1 AND 8', 'event BETWEEN 1 AND 9')
WHERE type = 'table' AND name = 'notifications';
PRAGMA writable_schema = RESET;
