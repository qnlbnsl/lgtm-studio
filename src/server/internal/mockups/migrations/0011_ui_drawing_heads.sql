-- A completed check, a running check and a redraw baseline can each follow
-- a drawing after the editor proves that its inputs survived a save.
-- NULL has no proof. An empty byte string follows this file's head. A
-- nonempty digest is bound to those exact bytes until the next proven save.
CREATE TABLE ui_drawing_heads (
    repository_id TEXT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    design_path TEXT NOT NULL,
    digest BYTEA NOT NULL CHECK (length(digest)>0),
    PRIMARY KEY (repository_id, design_path)
);

CREATE VIEW ui_item_proofs AS
SELECT i.*,
    CASE WHEN length(i.valid_digest)=0 THEN h.digest ELSE i.valid_digest END AS current_digest,
    CASE WHEN length(i.prior_digest)=0 THEN h.digest ELSE i.prior_digest END AS baseline_digest
FROM ui_items i LEFT JOIN ui_drawing_heads h
    ON h.repository_id=i.repository_id AND h.design_path=i.design_path;
