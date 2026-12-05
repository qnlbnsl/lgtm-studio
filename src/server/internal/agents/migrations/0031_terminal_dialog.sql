-- Issue 1931, rule 18 of the interactive parity design of 2026-12-04: the server keeps the text of
-- the dialog at which the program of an interactive agent waits, and since when the terminal has
-- been waiting. A wait counts for the agent's lead and for the owner only after the terminal has
-- been waiting without a break for the server's limit of a dialog: terminal_dialog_shown marks
-- that moment, so that a dialog that the program draws only for a moment is not a wait.
ALTER TABLE agents
    ADD COLUMN terminal_dialog_text text CHECK (octet_length(terminal_dialog_text) <= 2048),
    ADD COLUMN terminal_waiting_since timestamptz,
    ADD COLUMN terminal_dialog_shown boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT agents_terminal_dialog_whole CHECK (
        (terminal_dialog_text IS NULL) = (terminal_waiting_since IS NULL)
        AND (NOT terminal_dialog_shown OR terminal_dialog_text IS NOT NULL));
