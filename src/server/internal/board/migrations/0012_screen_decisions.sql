-- A screen decision belongs to the current agreement of the end result.
-- The mockup revision at the decision marks the end of the earlier designs.
ALTER TABLE project_stages
    ADD COLUMN screens_change boolean,
    ADD COLUMN screen_change_after_mockup_revision bigint,
    ADD CONSTRAINT project_stages_screen_decision CHECK (
        (screen_change_after_mockup_revision IS NOT NULL) = (screens_change IS TRUE)
        AND screen_change_after_mockup_revision >= 0
        AND (screens_change IS NULL OR end_result_agreed)
    );
