-- Stage 2, part 11: the roles of a machine. A machine runs agents, tests, or both, and at least
-- one role is on. test_slots is how many test items the machine runs at a time, where 0 means its
-- number of processors. test_tools holds the link's TestToolsFound of the last scan without its
-- memory cap, and test_memory_cap whether the machine reported the cap of rules 64 to 66; both are
-- absent until the machine reported its test tools.
ALTER TABLE machines
    ADD COLUMN runs_agents boolean NOT NULL DEFAULT true,
    ADD COLUMN runs_tests boolean NOT NULL DEFAULT false,
    ADD COLUMN test_slots integer NOT NULL DEFAULT 0 CHECK (test_slots BETWEEN 0 AND 4096),
    ADD COLUMN test_tools bytea,
    ADD COLUMN test_memory_cap boolean;
ALTER TABLE machines ADD CONSTRAINT machines_one_role CHECK (runs_agents OR runs_tests);
ALTER TABLE machines ADD CONSTRAINT machines_test_tools_together CHECK ((test_tools IS NULL) = (test_memory_cap IS NULL));
