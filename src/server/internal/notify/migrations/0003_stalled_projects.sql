-- A notification can say that nothing in a project moves.
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check,
    ADD CONSTRAINT notifications_event_check CHECK (event BETWEEN 1 AND 9);
