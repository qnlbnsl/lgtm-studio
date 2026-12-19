-- A user-defined preview never grants an agent access to its listener.
-- Each managed launch gets a fresh identity, even on the same port.
CREATE TABLE import_preview_launches (
    preview_id text PRIMARY KEY REFERENCES previews(id) ON DELETE CASCADE,
    agent_id text NOT NULL,
    checkout text NOT NULL,
    launch_id text NOT NULL
);
