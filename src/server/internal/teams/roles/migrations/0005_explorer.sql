-- Explorer instructions are fixed by Studio and are not owner role templates.
ALTER TABLE role_instructions DROP CONSTRAINT role_instructions_role_check;
ALTER TABLE role_instructions ADD CONSTRAINT role_instructions_role_check CHECK (role BETWEEN 1 AND 7);
