-- Questions stay on their selected graph even if a newer analysis finishes.
-- Retain the identifier after pruning so an old question never silently moves.
ALTER TABLE architecture_repositories ADD COLUMN question_graph_id text NOT NULL DEFAULT '';
