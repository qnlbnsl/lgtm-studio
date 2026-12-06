-- Review M1 of issue 272: a lead's lowering that its session applied waits until the lowerings of its
-- own workers are applied, so that no worker is stored above its lead. The requested level and its
-- done command stay until then.
ALTER TABLE agents ADD COLUMN level_waits boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD CONSTRAINT agents_level_waits CHECK (NOT level_waits OR requested_level IS NOT NULL);
