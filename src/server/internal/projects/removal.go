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
	if err != nil {
		return err
	}
	if err := failMachineSetups(ctx, tx, machineID); err != nil {
		return err
	}
	if err := archiveMachineRepositoryProjects(ctx, tx, machineID); err != nil {
		return err
	}
	if len(repositoryIDs) == 0 {
		return nil
	}

	if _, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE machine_id = $1`, machineID); err != nil {
		return err
	}
	if err := deleteOrphanRepositories(ctx, tx, repositoryIDs); err != nil {
		return err
	}

	return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repositoryRefreshKey, Change: store.Saved})
}

// deleteOrphanRepositories preserves tracked repositories and repositories with a remaining folder
// or project after the caller locks the repositories and removes the machine's folders.
func deleteOrphanRepositories(ctx context.Context, tx *store.Tx, repositoryIDs []string) error {
	_, err := tx.Exec(ctx, `
DELETE FROM repositories r
WHERE r.id = ANY($1) AND NOT r.tracked AND NOT EXISTS (
    SELECT 1 FROM repository_folders f WHERE f.repository_id = r.id
) AND NOT EXISTS (
    SELECT 1 FROM projects p WHERE p.repository_id = r.id
)`, repositoryIDs)
	return err
}

// failMachineSetups fails every set-up that the removed machine clones, or whose clone it left
// unknown. The repositories stay tracked and can be set up on another machine. The caller already
// locked the machine, and a set-up's repository has no folder there, so no repository lock is needed.
func failMachineSetups(ctx context.Context, tx *store.Tx, machineID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE repository_setups SET state = 'failed', failure = 'machine_removed'
WHERE machine_id = $1 AND (state = 'cloning' OR failure = 'unknown')`, machineID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repositoryRefreshKey, Change: store.Saved})
}

// archiveMachineRepositoryProjects archives the repository projects whose main checkout was on the
// removed machine. Their agents fail with "machine removed" and cannot run again, and the
// repository can then be set up, or given an agent, on another machine.
func archiveMachineRepositoryProjects(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
UPDATE projects SET archived = true
WHERE machine_id = $1 AND kind = 'repository' AND NOT archived
RETURNING id`, machineID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := tx.Record(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved}); err != nil {
			return err
		}
	}
	return nil
}
