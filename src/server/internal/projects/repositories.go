package projects

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const repositoryRefreshKey = "refresh"

type attachmentRefusal string

const (
	repositoryNotFound   attachmentRefusal = "repository_not_found"
	folderOwnedElsewhere attachmentRefusal = "folder_owned_elsewhere"
	repositoryMismatch   attachmentRefusal = "repository_mismatch"
	// otherRepository refuses a saved folder whose report names another repository than the one
	// that the server holds at its path (issue 2033).
	otherRepository attachmentRefusal = "other_repository"
)

func (refusal attachmentRefusal) Error() string { return string(refusal) }

func repositoryMatchesFolder(repository *webv1.Repository, facts *webv1.FolderFacts) bool {
	if repository.Remote != nil && facts.Remote != nil {
		saved, savedValid := normalizeOrigin(*repository.Remote)
		reported, reportedValid := normalizeOrigin(*facts.Remote)
		return savedValid && reportedValid && saved == reported
	}
	savedAbsent := repository.Remote == nil && !repository.RemoteOmitted
	reportedAbsent := facts.Remote == nil && !facts.RemoteOmitted
	return (savedAbsent || reportedAbsent) && repository.FirstCommit != nil && facts.FirstCommit != nil &&
		*repository.FirstCommit == *facts.FirstCommit
}

func insertRepository(ctx context.Context, tx *store.Tx, facts *webv1.FolderFacts) (string, error) {
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote, first_commit, remote_omitted)
VALUES ($1, $2, $3, $4, $5, $6)`, id, facts.Name, facts.MainBranch, facts.Remote, facts.FirstCommit, facts.RemoteOmitted)
	return id, err
}

// repositoryColumns selects a repository with its set-up and its folders, one row per folder.
const repositoryColumns = `
SELECT r.id, r.name, r.letters, r.main_branch, r.remote, r.first_commit, r.remote_omitted, r.tracked, r.clone_link,
       s.machine_id, s.state, s.failure, s.started_at,
       f.id, f.machine_id, f.resolved_path
FROM repositories r
LEFT JOIN repository_setups s ON s.repository_id = r.id
LEFT JOIN repository_folders f ON f.repository_id = r.id`

// loadRepository reads a complete repository projection from a single database snapshot. A removed
// repository is not found.
func loadRepository(ctx context.Context, q machines.Querier, id string) (*webv1.Repository, bool, error) {
	repositories, err := queryRepositories(ctx, q, repositoryColumns+`
WHERE r.id = $1 AND NOT r.removed
ORDER BY f.id`, id)
	if err != nil || len(repositories) == 0 {
		return nil, false, err
	}
	return repositories[0], true, nil
}

// queryRepositories reads the rows of repositoryColumns, ordered by repository, into projections.
func queryRepositories(ctx context.Context, q machines.Querier, sql string, args ...any) ([]*webv1.Repository, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var repositories []*webv1.Repository
	var current *webv1.Repository
	for rows.Next() {
		var repository webv1.Repository
		var setupMachine, setupState, setupFailure *string
		var setupStarted *time.Time
		var folderID, machineID, resolvedPath *string
		err := rows.Scan(&repository.Id, &repository.Name, &repository.Letters, &repository.MainBranch, &repository.Remote,
			&repository.FirstCommit, &repository.RemoteOmitted, &repository.Tracked, &repository.CloneLink,
			&setupMachine, &setupState, &setupFailure, &setupStarted, &folderID, &machineID, &resolvedPath)
		if err != nil {
			return nil, err
		}
		if current == nil || current.Id != repository.Id {
			current = &repository
			if setupMachine != nil && setupState != nil && setupStarted != nil {
				current.Setup = repositorySetup(*setupMachine, *setupState, setupFailure, *setupStarted)
			}
			repositories = append(repositories, current)
		}
		if folderID != nil {
			current.Folders = append(current.Folders, &webv1.RepositoryFolder{
				Id: *folderID, ClientId: *machineID, ResolvedPath: *resolvedPath,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return repositories, nil
}

// repositorySetup translates a stored set-up into its public form.
func repositorySetup(machineID, state string, failure *string, started time.Time) *webv1.RepositorySetup {
	setup := &webv1.RepositorySetup{
		ClientId: machineID, State: webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_CLONING,
		StartedAt: timestamppb.New(started),
	}
	if state == setupStateFailed {
		setup.State = webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_FAILED
		if failure != nil {
			setup.Failure = cloneFailureReasons[*failure]
		}
	}
	return setup
}
