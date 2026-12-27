package projects

import (
	"context"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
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

// PrivateRepositories tells which identifiers of repositories belong to private folders. An answer
// about a stored repository never changes, so it is kept.
type PrivateRepositories struct {
	db    *store.Store
	mu    sync.RWMutex
	known map[string]bool
}

// NewPrivateRepositories reads the identifiers from the database.
func NewPrivateRepositories(db *store.Store) *PrivateRepositories {
	return &PrivateRepositories{db: db, known: map[string]bool{}}
}

// Private returns the identifiers among ids that belong to private folders.
func (p *PrivateRepositories) Private(ctx context.Context, ids []string) (map[string]bool, error) {
	private := map[string]bool{}
	var unknown []string
	p.mu.RLock()
	for _, id := range ids {
		if scratch, ok := p.known[id]; !ok {
			unknown = append(unknown, id)
		} else if scratch {
			private[id] = true
		}
	}
	p.mu.RUnlock()
	if len(unknown) == 0 {
		return private, nil
	}
	read := map[string]bool{}
	err := p.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, "SELECT id, scratch FROM repositories WHERE id = ANY($1)", unknown)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var scratch bool
			if err := rows.Scan(&id, &scratch); err != nil {
				return err
			}
			read[id] = scratch
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, scratch := range read {
		p.known[id] = scratch
		if scratch {
			private[id] = true
		}
	}
	return private, nil
}
