-- A description may carry a second sentence in developer terms beside the plain one. The parity
-- work of 2026-12-18 follows Floorplan, whose switch for technical detail shows that sentence. A
-- description saved before has none, and the page then shows the plain sentence.
ALTER TABLE architecture_descriptions ADD COLUMN technical text NOT NULL DEFAULT '';
