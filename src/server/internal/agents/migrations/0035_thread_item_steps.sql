-- Issue 1967: the item that opens a project lead's session with the steps of a phase keeps the
-- owner's goal in its text and the message with the steps apart, with the phase's name, so that
-- the thread shows the goal as the owner's message and the steps on demand. Every other item has
-- neither.
ALTER TABLE thread_items
    ADD COLUMN steps_phase text,
    ADD COLUMN steps text,
    ADD CONSTRAINT thread_items_steps CHECK ((steps_phase IS NULL) = (steps IS NULL));
