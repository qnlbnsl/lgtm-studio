package projects

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RecordLeadBranch saves the reported branch of a start that Agents has accepted as current.
func (s *Service) RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error {
	if branch == nil {
		return nil
	}

	var projectID string
	err := tx.QueryRow(ctx, `
UPDATE projects SET branch = $2
WHERE lead_agent_id = $1 AND branch IS DISTINCT FROM $2
RETURNING id`, agentID, *branch).Scan(&projectID)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "projects", Key: projectID, Change: store.Saved})
}

// ReleaseLeadFolder clears the exact hold after Agents has confirmed cleanup.
func (s *Service) ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error {
	if firstCommit != nil && (len(*firstCommit) > 128 || !validFolderFactText(*firstCommit)) {
		firstCommit = nil
	}

	// Attachment and removal also lock the repository before changing its folders.
	var repositoryID, folderID, machineID string
	err := tx.QueryRow(ctx, `
SELECT p.repository_id, p.folder_id, p.machine_id
FROM projects p JOIN repositories r ON r.id = p.repository_id
WHERE p.lead_agent_id = $1
FOR UPDATE OF r`, agentID).Scan(&repositoryID, &folderID, &machineID)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}

	var checkoutCommit *string
	err = tx.QueryRow(ctx, `
UPDATE repository_folders
SET held_by_agent_id = NULL, first_commit = COALESCE(first_commit, $5)
WHERE id = $1 AND machine_id = $2 AND repository_id = $3 AND held_by_agent_id = $4
RETURNING first_commit`, folderID, machineID, repositoryID, agentID, firstCommit).Scan(&checkoutCommit)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil || firstCommit == nil || checkoutCommit == nil || *checkoutCommit != *firstCommit {
		return err
	}

	updated, err := tx.Exec(ctx, `
UPDATE repositories SET first_commit = $2
WHERE id = $1 AND first_commit IS NULL`, repositoryID, *firstCommit)
	if err != nil || updated.RowsAffected() == 0 {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "repositories", Key: repositoryID, Change: store.Saved})
}
