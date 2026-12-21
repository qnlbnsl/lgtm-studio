-- Skipping an import no longer exists, decided by the owner on 2026-12-20, so the basic setup has no storage.
-- The column previous_basic of import_github_delivery stays, because a follow-up import still advances the setup commit
-- that an earlier import published.
DROP TABLE basic_import_delivery;
ALTER TABLE repository_imports DROP COLUMN basic_base;
ALTER TABLE repository_imports DROP COLUMN basic_branch;
