-- An idle agent gives its process back, and the same session goes on in a later start. Its newest
-- assignment moves to that start. A binding that names the earlier start still names the assignment.
CREATE TABLE model_policy_released_starts (
 assignment_id text NOT NULL REFERENCES model_policy_assignments(id),
 start_id text NOT NULL,
 resolution_id text NOT NULL REFERENCES model_policy_resolutions(id),
 PRIMARY KEY(assignment_id,start_id)
);
