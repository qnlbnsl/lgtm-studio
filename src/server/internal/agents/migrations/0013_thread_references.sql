-- Stage 1, part 3: the thread item of a message keeps what the message names. The owner's message
-- keeps its references to tasks and statements of the project, in the message's order, each as
-- "task:<identifier>" or "statement:<number>". A delivered post keeps the post's identifier. The
-- posts belong to the Board part, so the identifier has no foreign key.
ALTER TABLE thread_items
    ADD COLUMN message_references text[] NOT NULL DEFAULT '{}',
    ADD COLUMN post_id text;
