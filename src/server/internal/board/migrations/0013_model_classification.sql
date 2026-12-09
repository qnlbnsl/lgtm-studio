-- Existing tasks remain explicitly unclassified until a lead supplies the missing boundaries.
ALTER TABLE tasks ADD COLUMN work_area integer NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN complexity_reason text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN required_capabilities integer[] NOT NULL DEFAULT '{}';
ALTER TABLE tasks ADD COLUMN read_only_boundary boolean NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN classification_revision bigint NOT NULL DEFAULT 1;
ALTER TABLE tasks ADD COLUMN paired_build_task_id text;
ALTER TABLE tasks ADD COLUMN whole_flow_review boolean NOT NULL DEFAULT false;
