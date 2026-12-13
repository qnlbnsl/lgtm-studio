-- The agent owns the thread and its live state. The chat owns its name and scope.
CREATE TABLE chats (
    id text PRIMARY KEY,
    scope text NOT NULL,
    repository_id text,
    project_id text,
    agent_id text NOT NULL UNIQUE,
    title text NOT NULL CHECK (title <> ''),
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    promotion_id text,
    promotion_goal text,
    promoted_project_id text,
    CHECK (
        (scope = 'global' AND repository_id IS NULL AND project_id IS NULL) OR
        (scope = 'repository' AND repository_id IS NOT NULL AND project_id IS NULL) OR
        (scope = 'project' AND repository_id IS NULL AND project_id IS NOT NULL)
    ),
    CHECK ((promotion_id IS NULL) = (promotion_goal IS NULL)),
    CHECK (scope = 'repository' OR (promotion_id IS NULL AND promoted_project_id IS NULL)),
    CHECK (promoted_project_id IS NULL OR promotion_id IS NULL)
);
CREATE INDEX chats_scope ON chats (scope, repository_id, project_id) WHERE promoted_project_id IS NULL;

CREATE TABLE chat_read_ups (
    repository_id text PRIMARY KEY,
    body text NOT NULL
);
