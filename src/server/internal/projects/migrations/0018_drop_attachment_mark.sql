-- The owner decided on 2026-12-06 that the attachment mark is removed (issue 2033). An attached
-- folder is identified by its resolved path and the root commits of its history, so the column of
-- the mark goes with its constraint. This follows the project codes of migration 17.
ALTER TABLE repository_folders DROP COLUMN attachment_mark;
