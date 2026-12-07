-- A compaction typed in the terminal has its own thread item and no enclosing prompt.
ALTER TABLE thread_output_items DROP CONSTRAINT thread_output_items_counters;
ALTER TABLE thread_output_items ADD CONSTRAINT thread_output_items_counters CHECK (
    turn > 0 AND (item_number > turn OR (kind = 'note' AND item_number = turn))
);
