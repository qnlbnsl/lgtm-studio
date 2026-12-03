-- Stage 2, part 9, sprint J: the action "Personal file", which the tool request_personal_file asks
-- for. The request is held by no runner, as a question of ask_owner is, and no standing rule
-- answers it.
ALTER TABLE requests DROP CONSTRAINT requests_action_check;
ALTER TABLE requests ADD CONSTRAINT requests_action_check CHECK (action BETWEEN 0 AND 8);
