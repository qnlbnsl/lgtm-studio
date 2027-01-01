-- The upgrade gate requires all imports on the previous release to finish.
-- Independent review now belongs to the complete project candidate.
DROP TABLE import_preview_passes;
DROP TABLE import_preview_observations;
DROP TABLE import_browser_waits;
DROP TABLE import_reviews;
ALTER TABLE sprints DROP COLUMN repair_after_task;
ALTER TABLE sprints DROP COLUMN acceptance_result;
