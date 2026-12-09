-- Models binds Codex and Cursor launches to the account credential revision.
-- Repair successful first sessions that predate the positive-revision requirement.
UPDATE sign_ins AS s SET revision = 1
WHERE s.revision = 0 AND s.harness <> 'antigravity'
    AND EXISTS (
        SELECT FROM sign_in_machines AS m
        WHERE m.sign_in_id = s.id AND m.has_session AND m.session_revision > 0
    );
