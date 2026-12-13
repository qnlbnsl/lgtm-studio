-- Board migrates before testruns. Read the version that was installed when
-- these tasks finished. Version 2 introduced admission records. Through
-- version 5, reviews (kind 3) were exempt even if they supplied a commit.
-- Only tasks already done can qualify. Any recorded admission still wins.
ALTER TABLE tasks ADD COLUMN legacy_test_exempt boolean NOT NULL DEFAULT false;
UPDATE tasks SET legacy_test_exempt = true
WHERE state = 'done' AND (
    NOT EXISTS (SELECT 1 FROM schema_migrations WHERE part = 'testruns' AND version >= 2)
    OR (kind = 3 AND NOT EXISTS (SELECT 1 FROM schema_migrations WHERE part = 'testruns' AND version >= 6))
);
