-- One start saves a batch in one transaction with a single creation time.
ALTER TABLE previews ADD COLUMN save_order integer NOT NULL DEFAULT 0;
