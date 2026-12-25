-- When the owner revoked the version. A run that began after that has nothing from it. A version that was
-- revoked before this step has no time, and what it ended then stays ended.
ALTER TABLE definitions ADD COLUMN revoked_at timestamptz;
