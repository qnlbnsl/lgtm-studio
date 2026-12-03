-- Stage 2, part 9, sprint I: a project's machine for new agents ("Runs on") and the two grants of
-- its leads. A grant's setting is numbered as LeadGrantSetting: 0 and 1 allow, 2 does not allow,
-- and 3 asks the owner. Granted is true after the owner accepted a lead's request for the grant,
-- until the owner withdraws it.
ALTER TABLE projects
    ADD COLUMN new_agents_machine_id text,
    ADD COLUMN lead_may_plan smallint NOT NULL DEFAULT 0 CHECK (lead_may_plan BETWEEN 0 AND 3),
    ADD COLUMN lead_may_plan_granted boolean NOT NULL DEFAULT false,
    ADD COLUMN lead_may_start smallint NOT NULL DEFAULT 0 CHECK (lead_may_start BETWEEN 0 AND 3),
    ADD COLUMN lead_may_start_granted boolean NOT NULL DEFAULT false;
