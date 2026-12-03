-- Stage 2, part 9, sprint B: the settings of a project and its deletion. Each optional value
-- replaces the value of the effective workflow, or of the service's settings, when it is set:
-- agent review, the rounds of a full review, the points of the stuck rule, a lead's cap of points,
-- the removal of agent credits and the account that pushes (numbered as lgtm.v1.GithubAs). Fix
-- sprints that users cannot see merge on their own, and the nightly full run is on, for a new
-- project. A deleted project stays as a row that no list shows; it cannot be restored.
ALTER TABLE projects
    ADD COLUMN agent_review boolean,
    ADD COLUMN full_rounds integer CHECK (full_rounds BETWEEN 1 AND 20),
    ADD COLUMN stuck_points integer CHECK (stuck_points BETWEEN 1 AND 100),
    ADD COLUMN lead_cap_points integer CHECK (lead_cap_points BETWEEN 0 AND 1000),
    ADD COLUMN auto_merge_fix boolean NOT NULL DEFAULT true,
    ADD COLUMN remove_credits boolean,
    ADD COLUMN github_as smallint CHECK (github_as BETWEEN 1 AND 2),
    ADD COLUMN check_action text,
    ADD COLUMN full_run_action text,
    ADD COLUMN nightly_full_run boolean NOT NULL DEFAULT true,
    ADD COLUMN deleted boolean NOT NULL DEFAULT false;
