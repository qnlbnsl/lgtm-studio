package projects

import (
	"context"
	"path"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyRepositoryMade applies creation evidence in Link's write under the authenticated machine lock.
func (s *Service) ApplyRepositoryMade(ctx context.Context, tx *store.Tx, machineID string, made *linkv1.RepositoryMade) error {
	id, commandID := made.GetOperationId(), made.GetCommandId()
	if !projectID.MatchString(id) || !projectID.MatchString(commandID) {
		return nil
	}
	var reported *linkv1.FolderFacts
	var failure string
	switch result := made.GetResult().(type) {
	case *linkv1.RepositoryMade_Facts:
		if result == nil || result.Facts == nil {
			return nil
		}
		reported = result.Facts
	case *linkv1.RepositoryMade_Refusal:
		if result == nil {
			return nil
		}
		failure = repositoryReportFailure(result.Refusal)
		if failure == "" {
			return nil
		}
	default:
		return nil
	}

	var state, name, root string
	var retentionStartedAt *time.Time
	err := tx.QueryRow(ctx, `
SELECT state, requested_name, expected_root, retention_started_at
FROM folder_operations
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND kind = 'create'
FOR UPDATE`, id, commandID, machineID).Scan(&state, &name, &root, &retentionStartedAt)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	switch state {
	case "open":
	case "unknown":
		// Read the database clock after the operation lock is held.
		var retained bool
		err := tx.QueryRow(ctx, `SELECT clock_timestamp() < $1::timestamptz + interval '24 hours'`,
			retentionStartedAt).Scan(&retained)
		if err != nil || !retained {
			return err
		}
	default:
		return nil
	}

	if failure != "" {
		return finishRepositoryOperation(ctx, tx, id, "failed", nil, &failure)
	}
	facts := creationFolderFacts(reported, name, root)
	if facts == nil {
		failure = "path_not_usable"
		return finishRepositoryOperation(ctx, tx, id, "failed", nil, &failure)
	}
	added, err := s.attachRepository(ctx, tx, machineID, nil, facts)
	if err != nil {
		return err
	}
	reply, err := proto.Marshal(&webv1.CreateRepositoryResponse{
		Repository: added.GetRepository(), Folder: added.GetFolder(),
	})
	if err != nil {
		return errInvalidFolderReply
	}
	return finishRepositoryOperation(ctx, tx, id, "succeeded", reply, nil)
}

func creationFolderFacts(facts *linkv1.FolderFacts, name, root string) *webv1.FolderFacts {
	resolved := path.Join(root, name)
	if path.Dir(resolved) != root || facts.GetResolvedPath() != resolved || facts.GetName() != name ||
		facts.GetMainBranch() != "main" || facts.GetCheckedOutBranch() != "main" ||
		!facts.GetClean() || facts.Remote != nil || facts.FirstCommit != nil || facts.GetRemoteOmitted() {
		return nil
	}
	return translateFolderFacts(facts)
}

func repositoryReportFailure(refusal linkv1.RepositoryRefusal) string {
	switch refusal {
	case linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS:
		return "repository_name_exists"
	case linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE:
		return "path_not_usable"
	case linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NOT_READABLE:
		return "not_readable"
	case linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_INITIALIZATION_FAILED:
		return "repository_initialization_failed"
	default:
		return ""
	}
}
