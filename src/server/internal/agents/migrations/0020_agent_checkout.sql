-- New workers and team leads keep the checkout chosen for their start.
-- Older agents use the checkout of their project.
ALTER TABLE agents ADD COLUMN checkout_folder_id text;
