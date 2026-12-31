ALTER TABLE link_connections ADD COLUMN disk_pressure_percent integer;
ALTER TABLE link_connections ADD COLUMN reserved_threads integer NOT NULL DEFAULT 0;
ALTER TABLE link_connections ADD COLUMN worker_cores integer NOT NULL DEFAULT 0;
ALTER TABLE link_connections ADD COLUMN resource_window integer NOT NULL DEFAULT 2;
