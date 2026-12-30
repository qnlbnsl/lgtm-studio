package testruns

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// MergeTestHead returns the exact local head a merge may use. A required
// empty head means the merge is held. A newer failed or unfinished retry
// supersedes a previous pass. A project cannot borrow another's result.
func (p *Part) MergeTestHead(ctx context.Context, tx *store.Tx, projectID string) (string, bool, error) {
	var text, head string
	err := tx.QueryRow(ctx, `
SELECT d.definition, coalesce((
    SELECT CASE WHEN t.full_certified AND (t.state = 'passed' OR (t.state='failed' AND t.accepted_failures<>'[]')) AND t.finished_at IS NOT NULL
                  AND NOT t.with_changes AND t.tree_id <> '' AND t.selection_error = ''
                  AND m.target = p.merge_target AND (m.published_head = '' OR m.published_head = t.commit)
                  AND NOT EXISTS (SELECT FROM test_base_merges b WHERE b.repository_id = r.id
                      AND b.branch = r.main_branch AND b.merged_at > t.created_at)
                THEN t.commit END
    FROM test_runs t WHERE t.repository_id = r.id AND t.project_id = p.id AND t.full_branch = p.branch
        AND t.class = 'full' AND t.scope = 2 AND t.definition_sha256 = d.sha256
        AND t.created_at >= m.requested_at AND t.created_at >= d.approved_at
    ORDER BY t.created_at DESC, t.id DESC LIMIT 1), '')
FROM projects p JOIN repositories r ON r.id = p.repository_id
JOIN test_definitions d ON d.repository_id = r.id
LEFT JOIN project_merges m ON m.project_id = p.id
WHERE p.id = $1 AND (p.merge_target = r.main_branch OR m.target = r.main_branch)`, projectID).Scan(&text, &head)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	definition, err := ParseDefinition(text)
	if err != nil {
		return "", true, nil
	}
	if definition.FullRun != "before_merge" {
		return "", false, nil
	}
	return head, true, nil
}

// RecordBaseMerge is called in the write that records a completed merge.
// No-op merges have no commit. Replayed reports count only once.
func (p *Part) RecordBaseMerge(ctx context.Context, tx *store.Tx, projectID string, done *linkv1.MergeDone) error {
	paths := done.GetChangedPaths()
	known := done.GetChangedPathsKnown()
	if len(paths) > 512 || slices.ContainsFunc(paths, func(name string) bool {
		return name == "" || len(name) > 4096
	}) {
		paths, known = nil, false
	}
	// A passing project run becomes relevant to the base only when that
	// same commit lands. Its merge itself happened after the run.
	_, err := tx.Exec(ctx, `
WITH merged AS (
INSERT INTO test_base_merges (repository_id, branch, project_id, merge_commit, merged_at, paths, paths_known)
SELECT p.repository_id, m.target, p.id, m.merge_commit, m.merged_at, $2, $3
FROM projects p JOIN project_merges m ON m.project_id = p.id
JOIN repositories r ON r.id = p.repository_id
WHERE p.id = $1 AND m.state = 'merged' AND m.merge_commit IS NOT NULL AND m.target = r.main_branch
ON CONFLICT DO NOTHING RETURNING repository_id, branch, project_id, merged_at
)
INSERT INTO test_full_progress (repository_id, branch, through_at)
SELECT b.repository_id, b.branch, max(t.created_at)
FROM merged b JOIN project_merges m ON m.project_id = b.project_id
JOIN test_runs t ON t.repository_id = b.repository_id AND t.project_id = b.project_id
WHERE t.class = 'full' AND t.scope = 2 AND t.full_certified AND t.state = 'passed'
  AND t.created_at >= m.requested_at AND t.finished_at <= b.merged_at
  AND t.commit = coalesce(nullif(m.published_head, ''), $4)
GROUP BY b.repository_id, b.branch
ON CONFLICT (repository_id, branch) DO UPDATE
SET through_at = greatest(test_full_progress.through_at, EXCLUDED.through_at)`, projectID, nonNil(paths), known, done.GetBranchHead())
	return err
}

func recordFullOutcome(ctx context.Context, tx *store.Tx, runID, repositoryID, outcome string) error {
	var text string
	var requested []string
	err := tx.QueryRow(ctx, `
SELECT t.definition, t.requested_suites FROM test_runs t JOIN repositories r ON r.id = t.repository_id
LEFT JOIN test_definitions d ON d.repository_id = r.id
WHERE t.id = $1 AND t.repository_id = $2 AND t.class = 'full' AND t.scope = 2
  AND t.finished_at IS NOT NULL AND NOT t.with_changes AND t.tree_id <> '' AND t.commit <> ''
  AND (d.repository_id IS NULL OR d.sha256 = t.definition_sha256)
  AND (t.project_id IS NOT NULL OR t.full_branch = r.main_branch)`, runID, repositoryID).Scan(&text, &requested)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	definition, err := ParseDefinition(text)
	if err != nil || len(requested) > 0 && len(requested) != len(definition.Suites) {
		return nil
	}
	if outcome != legPassed {
		if outcome != legFailed && outcome != legErrored {
			return nil
		}
		return recordIndexGaps(ctx, tx, runID, repositoryID, text, definition)
	}
	// The existing owner call may select only some suites even though
	// its scope is ALL. Empty lists and missing platforms are not proof.
	// Read only the expected names. A large full catalog can have far more
	// results than fit in a single in-memory list.
	for _, suite := range definition.Suites {
		var required []string
		for _, entry := range suite.Index {
			required = append(required, entry.Items...)
		}
		var complete bool
		if err := tx.QueryRow(ctx, `
SELECT NOT EXISTS (
    SELECT FROM unnest($3::text[]) platforms(os)
    LEFT JOIN test_legs l ON l.run_id = $1 AND l.suite_key = $2 AND l.os = platforms.os
    WHERE l.run_id IS NULL OR l.state <> 'passed' OR l.items = 0 OR l.archived_items_done <> l.items
       OR l.archived_items_failed <> 0 OR NOT EXISTS (
           SELECT FROM test_results i WHERE i.run_id = l.run_id AND i.suite_key = l.suite_key
             AND i.os = l.os AND i.outcome = 1)
       OR EXISTS (SELECT FROM unnest($4::text[]) expected(item) WHERE NOT EXISTS (
           SELECT FROM test_results i WHERE i.run_id = l.run_id AND i.suite_key = l.suite_key
             AND i.os = l.os AND i.item = expected.item AND i.outcome = 1))
)`, runID, suite.Key, suite.OS, required).Scan(&complete); err != nil {
			return err
		}
		if !complete {
			_, err = tx.Exec(ctx, `
UPDATE test_runs SET selection_error = $2 WHERE id = $1 AND selection_error = ''`, runID,
				"The full run cannot count because suite "+suite.Key+" lacks passing results for a required platform or indexed test.")
			return err
		}
	}
	_, err = tx.Exec(ctx, `
WITH certified AS (
    UPDATE test_runs SET full_certified = true WHERE id = $1 AND selection_error = ''
    RETURNING repository_id, full_branch, created_at, project_id
)
INSERT INTO test_full_progress (repository_id, branch, through_at)
SELECT repository_id, full_branch, created_at FROM certified WHERE project_id IS NULL
ON CONFLICT (repository_id, branch) DO UPDATE
SET through_at = greatest(test_full_progress.through_at, EXCLUDED.through_at)`, runID)
	return err
}
