-- An older waiting message may become active after a newer opening.
-- The permanent check still bounds the start by the last item number.
DROP TRIGGER agents_start_turn_insert;
DROP TRIGGER agents_start_turn_update;
ALTER TABLE thread_items ADD COLUMN turn_opened_at TEXT;
