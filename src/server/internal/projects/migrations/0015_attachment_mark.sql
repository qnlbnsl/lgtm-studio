-- An attached folder keeps the attachment mark that its client wrote into the folder's Git folder,
-- and every start in the folder names it (issue 1718). A folder attached before the mark existed
-- gets a random mark that no folder holds, so its starts are refused until the folder is added
-- again, which stores the mark that the client reports then.
ALTER TABLE repository_folders
    ADD COLUMN attachment_mark text NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', '')
        CONSTRAINT repository_folders_attachment_mark CHECK (attachment_mark ~ '^[0-9a-f]{32}$');
