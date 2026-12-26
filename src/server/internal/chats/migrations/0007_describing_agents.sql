-- A repository has one Architecture conversation that the person talks to. The agents that only
-- describe a share of its map have conversations of their own, which no list shows (2026-12-26).
ALTER TABLE chats ADD COLUMN architecture_describer boolean NOT NULL DEFAULT false;
