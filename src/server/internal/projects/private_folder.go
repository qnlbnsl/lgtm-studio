package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AddPrivateFolder stores the private folder of owner, which is a project without a repository or
// an agent that gets no checkout, and returns its identifier, its repository and its name. The
// machine makes the folder at the first start. The private folders of a project share one scratch
// row in repositories, which no list shows.
func AddPrivateFolder(ctx context.Context, tx *store.Tx, machineID, projectID, owner, name string) (folderID, repositoryID, folder string, err error) {
	_, commit := projectfolder.FirstCommit()
	err = tx.QueryRow(ctx, `
SELECT r.id FROM repositories r WHERE r.scratch AND (EXISTS (SELECT FROM projects p WHERE p.id = $1 AND p.repository_id = r.id)
    OR EXISTS (SELECT FROM agents a JOIN repository_folders f ON f.id = a.checkout_folder_id WHERE a.project_id = $1 AND f.repository_id = r.id))
ORDER BY r.id LIMIT 1`, projectID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		if repositoryID, err = store.NewID(); err != nil {
			return "", "", "", err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, first_commit, root_commits, remote_omitted, scratch) VALUES ($1, $2, $3, $4, $5, false, true)`,
			repositoryID, name, projectfolder.MainBranch, commit, []string{commit})
	}
	if err != nil {
		return "", "", "", err
	}
	if folderID, err = store.NewID(); err != nil {
		return "", "", "", err
	}
	folder = projectfolder.Name(owner)
	_, err = tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, root_commits) VALUES ($1, $2, $3, $4, $5, $6)`,
		folderID, repositoryID, machineID, folder, commit, []string{commit})
	return folderID, repositoryID, folder, err
}

// WithoutRepository reports whether a project works in a private folder of its machine.
func WithoutRepository(ctx context.Context, q machines.Querier, projectID string) (bool, error) {
	var scratch bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM projects p JOIN repositories r ON r.id = p.repository_id WHERE p.id = $1 AND r.scratch)", projectID).Scan(&scratch)
	return scratch, err
}
