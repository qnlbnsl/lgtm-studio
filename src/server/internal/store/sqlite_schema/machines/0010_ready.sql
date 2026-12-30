ALTER TABLE machines ADD COLUMN ready_at TEXT;
-- A machine that was approved before this rule has finished its first start.
UPDATE machines SET ready_at = approved_at WHERE approval = 'approved';
