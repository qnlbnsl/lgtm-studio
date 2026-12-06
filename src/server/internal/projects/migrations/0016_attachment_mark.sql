-- An attached folder keeps the attachment mark that its client wrote into the folder's Git folder,
-- and every command that runs or writes in the folder names it (issue 1718). A folder without a mark
-- never takes one, and its client refuses every command for it as a changed folder (decision of
-- 2026-12-05). The column stays nullable, because removing such a folder is not a plain cascade.
ALTER TABLE repository_folders
    ADD COLUMN attachment_mark text
        CONSTRAINT repository_folders_attachment_mark CHECK (attachment_mark ~ '^[0-9a-f]{32}$');
