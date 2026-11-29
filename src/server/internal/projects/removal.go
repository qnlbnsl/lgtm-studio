package projects

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RemoveMachine closes outstanding folder operations and removes repository
// membership in Link's write while Machines holds the machine lock.
func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	if _, err := tx.Exec(ctx, `
UPDATE folder_operations
SET state = 'failed', reply = NULL, failure = 'machine_removed', deferred_outcome = NULL,
    retention_started_at = CASE WHEN kind = 'create'
        THEN COALESCE(retention_started_at, clock_timestamp())
        ELSE retention_started_at
    END
WHERE machine_id = $1 AND state IN ('open', 'unknown')`, machineID); err != nil {
		return err
	}

	// Attachments and removals share these locks. Sorting the repository rows
	// makes concurrent removals acquire overlapping locks in the same order.
	rows, err := tx.Query(ctx, `
SELECT id FROM repositories
WHERE id IN (SELECT repository_id FROM repository_folders WHERE machine_id = $1)
ORDER BY id
FOR UPDATE`, machineID)
	if err != nil {
		return err
	}
	repositoryIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(repositoryIDs) == 0 {
		return err
	}

	if _, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE machine_id = $1`, machineID); err != nil {
		return err
	}
	if err := deleteOrphanRepositories(ctx, tx, repositoryIDs); err != nil {
		return err
	}

	return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repositoryRefreshKey, Change: store.Saved})
}

// deleteOrphanRepositories preserves repositories with a remaining folder or
// project after the caller locks the repositories and removes the machine's folders.
func deleteOrphanRepositories(ctx context.Context, tx *store.Tx, repositoryIDs []string) error {
	_, err := tx.Exec(ctx, `
DELETE FROM repositories r
WHERE r.id = ANY($1) AND NOT EXISTS (
    SELECT 1 FROM repository_folders f WHERE f.repository_id = r.id
) AND NOT EXISTS (
    SELECT 1 FROM projects p WHERE p.repository_id = r.id
)`, repositoryIDs)
	return err
}
