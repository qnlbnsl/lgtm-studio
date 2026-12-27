-- When an approved machine was ready for work for the first time. Absent until then.
ALTER TABLE machines ADD COLUMN ready_at timestamptz;
-- A machine that was approved before this rule has finished its first start.
UPDATE machines SET ready_at = approved_at WHERE approval = 'approved';
