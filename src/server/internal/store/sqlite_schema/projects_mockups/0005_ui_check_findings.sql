-- What the last check of a drawn state found beside the regions: the layer that breaks the placement,
-- and the layers that the drawing holds only as pictures. Empty when there is nothing to say.
ALTER TABLE ui_items ADD COLUMN placement_problem TEXT NOT NULL DEFAULT '';
ALTER TABLE ui_items ADD COLUMN picture_layers TEXT NOT NULL DEFAULT '';
