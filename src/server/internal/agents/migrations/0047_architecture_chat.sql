-- The dedicated Architecture agent of a repository is a global chat that carries the tool set
-- AGENT_TOOL_SET_ARCHITECTURE and nothing else (decision of 2026-12-15). The mark says which
-- global chat it is, so that a resume sends the same tool set and the tool route can check it.
ALTER TABLE agents ADD COLUMN architecture_chat boolean NOT NULL DEFAULT false
    CHECK (NOT architecture_chat OR role = 'global_chat');
