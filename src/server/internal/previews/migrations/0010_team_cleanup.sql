-- Only a team launch names a cleanup time. An owner restart clears it.
-- An older launch has no proof of who started the current process.
ALTER TABLE import_preview_launches ADD COLUMN team_cleanup_at timestamptz;
-- An owner restart remains a blocker until it answers, but cannot verify team work.
ALTER TABLE import_preview_launches ADD COLUMN owner_started boolean NOT NULL DEFAULT false;
-- A replaced failure can stay running. Only cleanup sends the team's stop.
ALTER TABLE import_preview_launches ADD COLUMN team_retiring boolean NOT NULL DEFAULT false;
