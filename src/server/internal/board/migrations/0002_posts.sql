-- Stage 1, part 3, sprint A: the Message board of a project. Its channels, its posts, and the last
-- post of each channel that each agent and the owner read.
--
-- The parts migrate in the order of their names, so these tables name the records of the Projects
-- and Agents parts by identifier only, without a foreign key.

CREATE TABLE channels (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    -- 1 is the channel of a lead's team, 2 a direct channel, and 3 the channel of a project's leads.
    kind integer NOT NULL,
    name text NOT NULL,
    -- The lead of a team channel.
    lead_agent_id text,
    -- The two members of a direct channel. member_b is empty when the second member is the owner.
    -- Two agents are stored in the order of their identifiers.
    member_a text,
    member_b text,
    -- The sequence of the channel's newest post.
    last_sequence bigint NOT NULL DEFAULT 0,
    last_post_at timestamptz,
    archived boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    CONSTRAINT channels_fields CHECK (
        kind BETWEEN 1 AND 3 AND last_sequence >= 0
        AND octet_length(name) BETWEEN 1 AND 512
        AND ((kind = 1) = (lead_agent_id IS NOT NULL))
        AND ((kind = 2) = (member_a IS NOT NULL AND member_b IS NOT NULL))
    )
);

CREATE INDEX channels_project ON channels (project_id, created_at, id);
-- Each lead's team has one channel.
CREATE UNIQUE INDEX channels_team ON channels (lead_agent_id) WHERE kind = 1;
-- Two members share at most one direct channel in a project.
CREATE UNIQUE INDEX channels_direct ON channels (project_id, member_a, member_b) WHERE kind = 2;

CREATE TABLE posts (
    id text PRIMARY KEY,
    -- The order in which the posts of the server were written. Every post of a project is written
    -- under the lock of the project's machine, so this order agrees with each channel's sequence.
    ord bigint GENERATED ALWAYS AS IDENTITY,
    project_id text NOT NULL,
    channel_id text NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    sequence bigint NOT NULL,
    -- The agent that wrote the post. It is absent for the owner.
    author_agent_id text,
    kind integer NOT NULL,
    text text NOT NULL,
    to_agent_ids text[] NOT NULL,
    to_owner boolean NOT NULL,
    needs_reply boolean NOT NULL,
    -- 1 needs no reply, 2 is open, 3 is answered, and 4 is closed by the owner.
    status integer NOT NULL,
    reply_to_post_id text REFERENCES posts (id),
    task_id text,
    sent_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    answered_at timestamptz,
    CONSTRAINT posts_sequence UNIQUE (channel_id, sequence),
    CONSTRAINT posts_fields CHECK (
        sequence > 0 AND kind BETWEEN 1 AND 8
        AND octet_length(text) BETWEEN 1 AND 8192
        AND cardinality(to_agent_ids) <= 256
        AND status BETWEEN 1 AND 4
        AND (status = 1) = (NOT needs_reply)
        AND (status IN (3, 4)) = (answered_at IS NOT NULL)
    )
);

CREATE INDEX posts_project ON posts (project_id, ord);
CREATE INDEX posts_channel ON posts (channel_id, sequence);
-- The open posts of a project, and of each author, which counts at most 16 of them.
CREATE INDEX posts_open ON posts (project_id, ord) WHERE status = 2;
CREATE INDEX posts_open_author ON posts (author_agent_id) WHERE status = 2;

-- The sequence of the last post of a channel that a reader read. The reader is an agent's
-- identifier, or empty for the owner.
CREATE TABLE channel_reads (
    channel_id text NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    reader text NOT NULL,
    sequence bigint NOT NULL,
    PRIMARY KEY (channel_id, reader),
    CONSTRAINT channel_reads_fields CHECK (sequence >= 0)
);
