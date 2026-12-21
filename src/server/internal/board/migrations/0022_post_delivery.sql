-- The first Answer owns the return delivery. A workflow event can be
-- observed again after a restart without issuing a second handoff.
ALTER TABLE posts ADD COLUMN answered_by text;
ALTER TABLE posts ADD COLUMN action_required boolean NOT NULL DEFAULT false;
ALTER TABLE posts ADD COLUMN event_key text;
CREATE UNIQUE INDEX posts_event ON posts(project_id,event_key) WHERE event_key IS NOT NULL;
CREATE INDEX posts_answer ON posts(answered_by) WHERE answered_by IS NOT NULL;
