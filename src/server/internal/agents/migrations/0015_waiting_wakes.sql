-- Stage 1, second review of teams, tasks and the build loop: the wake of a post that its agent
-- cannot receive now waits in the queue of notices, as survival's rules for messages say. The
-- waiting wake keeps its post's identifier, so the delivered message links to the post. The posts
-- belong to the Board part, so the identifier has no foreign key.
ALTER TABLE agent_waiting_notices ADD COLUMN post_id text;
ALTER TABLE agent_waiting_notices ADD CONSTRAINT agent_waiting_notices_post CHECK (
    post_id IS NULL OR (post_id <> '' AND origin IN ('owner', 'agent'))
);
