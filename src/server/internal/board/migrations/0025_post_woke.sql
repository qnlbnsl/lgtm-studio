-- True when the post reached an actor who must act: it woke an agent, or it is for the owner. Only
-- such a post makes the same request a repeat.
ALTER TABLE posts ADD COLUMN woke boolean NOT NULL DEFAULT false;
