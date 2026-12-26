-- The owner's decision belongs to one import session. A new session
-- starts only when the runner confirms the resumed lead.
ALTER TABLE projects ADD COLUMN import_session_number bigint NOT NULL DEFAULT 1;
ALTER TABLE projects ADD COLUMN import_end_requested boolean NOT NULL DEFAULT false;
