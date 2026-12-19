-- The owner's consent that leads and builders of a team read the map of the repository. The
-- parity work of 2026-12-18 follows Floorplan, whose later coding sessions look things up in the
-- map with consent. The consent belongs to the repository, and it is off until the owner turns it on.
ALTER TABLE architecture_repositories ADD COLUMN map_for_agents boolean NOT NULL DEFAULT false;
