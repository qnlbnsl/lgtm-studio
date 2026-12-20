-- Older runners report no measurements. Keep that distinct from a small job.
ALTER TABLE test_jobs ADD COLUMN peak_memory_bytes bigint;
ALTER TABLE test_jobs ADD COLUMN command_peak_bytes bigint;
ALTER TABLE test_jobs ADD COLUMN peak_workers integer;

CREATE INDEX test_jobs_memory_samples ON test_jobs (suite_key, os, ended_at DESC)
  WHERE state = 'finished' AND peak_workers > 0;
