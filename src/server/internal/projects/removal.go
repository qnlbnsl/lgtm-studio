package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var errLocalRepositoryChanged = store.NewDomainError("The repository changed during removal.")

const repositoryRemovalMachines = `
SELECT machine_id FROM repository_folders WHERE repository_id = $1
UNION SELECT machine_id FROM projects WHERE repository_id = $1
UNION SELECT a.machine_id FROM agents a JOIN projects p ON p.id = a.project_id WHERE p.repository_id = $1`

// removeLocalRepository stops the agents of the repository's projects and detaches all of its folders. It
// locks their machines and those of the projects and agents before the repository, as attachment and
// agent starts do. A refusal undoes the stops with the write.
func (s *Service) removeLocalRepository(ctx context.Context, tx *store.Tx, id string) error {
	rows, err := tx.Query(ctx, repositoryRemovalMachines+` ORDER BY machine_id`, id)
	if err != nil {
		return err
	}
	machineIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, machineID := range machineIDs {
		if _, err := s.registry.Lock(ctx, tx, machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
			return err
		}
	}
	if s.agents != nil {
		rows, err := tx.Query(ctx, `SELECT id FROM projects WHERE repository_id = $1 AND NOT archived AND NOT deleted ORDER BY id`, id)
		if err != nil {
			return err
		}
		live, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, project := range live {
			if err := s.agents.StopProjectAgents(ctx, tx, project); err != nil {
				return err
			}
		}
	}
	var tracked bool
	err = tx.QueryRow(ctx, `SELECT tracked FROM repositories WHERE id = $1 AND NOT removed FOR UPDATE`, id).Scan(&tracked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errTrackRepositoryMissing
	case err != nil:
		return err
	case tracked:
		return errLocalRepositoryChanged
	}
	// A folder or project on a machine outside the locked set may have been added while waiting.
	var changed, attached bool
	var running string
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM (`+repositoryRemovalMachines+`) AS m WHERE m.machine_id <> ALL($2::text[])),
       EXISTS (SELECT FROM repository_folders WHERE repository_id = $1),
       `+repositoryRunning, id, machineIDs).Scan(&changed, &attached, &running); err != nil {
		return err
	}
	if changed {
		return errLocalRepositoryChanged
	}
	if refusal, runs := repositoryRunningRefusals[running]; runs {
		return refusal
	}

	rows, err = tx.Query(ctx, `SELECT id FROM projects WHERE repository_id = $1 ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return err
	}
	projectIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if !attached && len(projectIDs) == 0 {
		return errTrackNotTracked
	}
	// Merge requests and approvals take these project locks. Read merge state after locking.
	if err := requireNoOpenProjectMerges(ctx, tx, projectIDs); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
UPDATE agents SET checkout_folder_id = NULL
WHERE checkout_folder_id IN (SELECT id FROM repository_folders WHERE repository_id = $1)`, id); err != nil {
		return err
	}
	archived, err := tx.Exec(ctx, `UPDATE projects SET archived = true, folder_id = '' WHERE repository_id = $1`, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM project_pauses WHERE project_id = ANY($1)`, projectIDs); err != nil {
		return err
	}
	for _, project := range projectIDs {
		if err := releaseImport(ctx, tx, project); err != nil {
			return err
		}
	}
	if archived.RowsAffected() > 0 {
		if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: agentsRefreshKey, Change: store.Saved}); err != nil {
			return err
		}
	}
	// Deleting the attachment also deletes its holds. No command is sent to any machine.
	if _, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE repository_id = $1`, id); err != nil {
		return err
	}
	return forgetRepository(ctx, tx, id)
}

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
	if err := recordMachineProjectRemoval(ctx, tx, machineID); err != nil {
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

// recordMachineProjectRemoval archives repository projects so another machine can host their
// repositories. One refresh publishes their archival and the display names captured at deletion.
func recordMachineProjectRemoval(ctx context.Context, tx *store.Tx, machineID string) error {
	var changed bool
	err := tx.QueryRow(ctx, `
WITH archived AS (
    UPDATE projects SET archived = true
    WHERE machine_id = $1 AND kind = 'repository' AND NOT archived
    RETURNING id
)
SELECT EXISTS (SELECT FROM archived) OR EXISTS (
    SELECT FROM projects WHERE machine_id = $1 AND NOT deleted AND removed_machine_name IS NOT NULL
)`, machineID).Scan(&changed)
	if err != nil || !changed {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectsRefreshKey, Change: store.Saved})
}
