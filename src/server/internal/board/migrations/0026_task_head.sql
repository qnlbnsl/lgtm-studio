-- The commit that the runner read at the head of the worker's checkout when the task finished. A review
-- of a task without a commit reads this one. Null when the runner could not read it.
ALTER TABLE tasks ADD COLUMN head_commit text;
