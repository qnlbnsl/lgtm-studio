-- Stage 2, part 10: the owner's replacing text of each role (rules 39 to 41), and the larger bound
-- of the composed instructions, which now carry the guardrail text after the role's text (rule 17).
CREATE TABLE role_texts (
    role integer PRIMARY KEY CHECK (role BETWEEN 1 AND 6),
    text text NOT NULL CHECK (octet_length(text) BETWEEN 1 AND 24576),
    changed_at timestamptz NOT NULL
);

ALTER TABLE role_instructions DROP CONSTRAINT role_instructions_text_check;
ALTER TABLE role_instructions ADD CONSTRAINT role_instructions_text_check CHECK (octet_length(text) <= 53248);
