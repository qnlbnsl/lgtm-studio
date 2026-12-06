-- The owner decided on 2026-12-06 that the attachment mark is removed (issue 2033). An attached
-- folder is identified by its resolved path, its first commit and its remote, so the column of the
-- mark goes with its constraint.
ALTER TABLE repository_folders DROP COLUMN attachment_mark;
