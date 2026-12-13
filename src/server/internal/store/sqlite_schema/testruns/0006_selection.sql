ALTER TABLE test_runs ADD COLUMN selection ANY CHECK (json_valid(selection) OR selection IS NULL);
ALTER TABLE test_runs ADD COLUMN selection_error TEXT NOT NULL DEFAULT '';
ALTER TABLE test_runs ADD COLUMN test_files ANY NOT NULL DEFAULT '{}' CHECK (json_valid(test_files));
ALTER TABLE test_runs ADD COLUMN test_hashes ANY NOT NULL DEFAULT '{}' CHECK (json_valid(test_hashes));
ALTER TABLE test_task_runs ADD COLUMN frozen_tests ANY NOT NULL DEFAULT '{}' CHECK (json_valid(frozen_tests));
