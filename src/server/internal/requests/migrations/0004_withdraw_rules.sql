-- Withdrawn rules still describe how past requests were answered.
ALTER TABLE permission_rules ADD COLUMN removed_at timestamptz;

DROP INDEX permission_rules_match;
CREATE UNIQUE INDEX permission_rules_match
    ON permission_rules (project_id, allow, action, match_kind, match_text, tool_server)
    WHERE removed_at IS NULL;
