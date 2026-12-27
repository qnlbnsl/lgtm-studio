-- Whether the owner wrote the message that opened the last start. LGTM Studio's own opening can have the same words.
ALTER TABLE agents ADD COLUMN owner_opening boolean NOT NULL DEFAULT false;
