-- An attached folder keeps the attachment mark that its client wrote into the folder's Git folder,
-- and every command that runs or writes in the folder names it (issue 1718). A folder attached
-- before the mark existed has none: its first command asks the client to adopt the folder's mark,
-- and the server stores the reported mark once, while the folder still has none.
ALTER TABLE repository_folders
    ADD COLUMN attachment_mark text
        CONSTRAINT repository_folders_attachment_mark CHECK (attachment_mark ~ '^[0-9a-f]{32}$');
