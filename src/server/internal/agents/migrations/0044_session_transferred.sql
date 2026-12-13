-- A confirmed restore retires this checkpoint even if the destination later
-- loses its local session, starts a fresh conversation or is deleted.
ALTER TABLE native_session_backups ADD COLUMN transferred boolean NOT NULL DEFAULT false;

UPDATE native_session_backups SET transferred = true
WHERE id IN (
    SELECT r.backup_id FROM native_session_restores r
    JOIN agents d ON d.id = r.agent_id WHERE d.session_id IS NOT NULL
);
