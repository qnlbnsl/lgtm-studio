package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// FolderHolds reports whether this agent or another agent holds a folder.
func FolderHolds(ctx context.Context, q machines.Querier, folderID, agentID string) (own, other bool, err error) {
	err = q.QueryRow(ctx, `
SELECT coalesce(f.held_by_agent_id = $2, false) OR EXISTS (
           SELECT FROM folder_holds WHERE folder_id = f.id AND agent_id = $2),
       coalesce(f.held_by_agent_id <> $2, false) OR EXISTS (
           SELECT FROM folder_holds WHERE folder_id = f.id AND agent_id <> $2)
FROM repository_folders f WHERE f.id = $1`, folderID, agentID).Scan(&own, &other)
	return own, other, err
}

// AddFolderHold reserves a folder for one start under the caller's machine lock.
func AddFolderHold(ctx context.Context, tx *store.Tx, folderID, agentID, startID string) error {
	_, err := tx.Exec(ctx, "INSERT INTO folder_holds (folder_id, agent_id, start_id) VALUES ($1, $2, $3)",
		folderID, agentID, startID)
	return err
}

// RemoveFolderHold releases only the specified start under the caller's machine lock.
func RemoveFolderHold(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	_, err := tx.Exec(ctx, "DELETE FROM folder_holds WHERE agent_id = $1 AND start_id = $2", agentID, startID)
	return err
}

// ReserveLeadFolder records the exact start and maintains the legacy lead holder for existing readers.
func ReserveLeadFolder(ctx context.Context, tx *store.Tx, folderID, agentID, startID string) error {
	return ReserveLeadFolderBeside(ctx, tx, folderID, agentID, startID, nil)
}

// ReserveLeadFolderBeside reserves a folder for a lead's start while the named agents, the lead's
// own workers, may still hold it. Any other hold refuses the reservation.
func ReserveLeadFolderBeside(ctx context.Context, tx *store.Tx, folderID, agentID, startID string, beside []string) error {
	if beside == nil {
		beside = []string{}
	}
	tag, err := tx.Exec(ctx, `
UPDATE repository_folders f SET held_by_agent_id = $2
WHERE f.id = $1 AND f.held_by_agent_id IS NULL
    AND NOT EXISTS (SELECT FROM folder_holds WHERE folder_id = f.id AND agent_id <> ALL ($3::text[]))`,
		folderID, agentID, beside)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errProjectFolderHeld
	}
	return AddFolderHold(ctx, tx, folderID, agentID, startID)
}

// LeadWorktree is the worktree of a work project's lead: the project's branch, and the merge
// target, from whose head the runner creates the branch when it does not exist.
type LeadWorktree struct {
	Branch, StartPoint string
}

// LeadWorktreeOf returns the worktree of the lead of a work project. Such a lead holds no folder.
// It opens the project's folder without claiming it, and works in a worktree on the branch. The
// lead of a repository project, and of a project from before stage 1, works in the project's
// folder itself, and the result is false.
func LeadWorktreeOf(ctx context.Context, q machines.Querier, agentID string) (LeadWorktree, bool, error) {
	var worktree LeadWorktree
	err := q.QueryRow(ctx, `
SELECT branch, merge_target FROM projects
WHERE lead_agent_id = $1 AND kind IN ('work', 'import')`, agentID).Scan(&worktree.Branch, &worktree.StartPoint)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeadWorktree{}, false, nil
	}
	return worktree, err == nil, err
}
