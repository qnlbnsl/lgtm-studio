-- A project without a repository works in a private folder of its machine. Its row in repositories is
-- a scratch row, which no list shows. Decided on 2026-12-24.
ALTER TABLE repositories ADD COLUMN scratch boolean NOT NULL DEFAULT false;
