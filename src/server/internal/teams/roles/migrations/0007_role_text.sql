-- The text of the role alone, without the agent's name and the guardrail text. A task of another
-- sprint fits the start only when that sprint keeps the same text.
ALTER TABLE role_instructions ADD COLUMN role_text text NOT NULL DEFAULT '';
