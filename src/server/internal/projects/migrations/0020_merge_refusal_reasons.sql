-- A merge is also refused because its main checkout is not a Git repository (13) or holds another
-- repository than the saved one (14), the faults of the rule of identity of issue 2033.
ALTER TABLE project_merges DROP CONSTRAINT project_merges_refusal_check;
ALTER TABLE project_merges ADD CONSTRAINT project_merges_refusal_check CHECK (refusal BETWEEN 1 AND 14);
