package projects

import (
	"context"
	"errors"
	"path"
	"strings"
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
	// A new repository is attached only with its mark (issue 1718).
	mark := reportedAttachmentMark(reported)
	if mark == "" {
		failure = "folder_not_marked"
		return finishRepositoryOperation(ctx, tx, id, "failed", nil, &failure)
	}
	added, err := s.attachRepository(ctx, tx, machineID, nil, facts, mark)
	if refusal, ok := err.(attachmentRefusal); ok {
		// A new repository at a path that the server holds for another folder is refused as a
		// changed folder, and the stored folder keeps its mark (issue 1718).
		failure = string(refusal)
		return finishRepositoryOperation(ctx, tx, id, "failed", nil, &failure)
	}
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
	if !reportedCreationPath(facts.GetResolvedPath(), root, name) || facts.GetName() != name ||
		facts.GetMainBranch() != "main" || facts.GetCheckedOutBranch() != "main" ||
		!facts.GetClean() || facts.Remote != nil || facts.FirstCommit != nil || facts.CurrentCommit != nil ||
		facts.GetRemoteOmitted() {
		return nil
	}
	return translateFolderFacts(facts)
}

// A home-relative workspace is expanded by the authenticated client. Its reported folder must
// still be a direct child of the workspace, with the relative components requested by the owner.
func reportedCreationPath(resolved, root, name string) bool {
	if !path.IsAbs(resolved) || path.Clean(resolved) != resolved || path.Base(resolved) != name {
		return false
	}
	if root == "~" {
		return true
	}
	if relative, ok := strings.CutPrefix(root, "~/"); ok {
		return strings.HasSuffix(path.Dir(resolved), "/"+relative)
	}
	return path.Dir(resolved) == root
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

// ApplyRepositoryCloned applies the report of a clone in Link's write under the authenticated
// machine lock. A clone stores its folder on the tracked repository, clears the set-up, and starts
// the repository's agent on the folder with the setup message. A refusal fails the set-up, and the
// repository stays tracked. A report that names no set-up of this machine and command is consumed.
func (s *Service) ApplyRepositoryCloned(ctx context.Context, tx *store.Tx, machineID string, cloned *linkv1.RepositoryCloned) error {
	operationID, commandID := cloned.GetOperationId(), cloned.GetCommandId()
	if !projectID.MatchString(operationID) || !projectID.MatchString(commandID) {
		return nil
	}
	var reported *linkv1.FolderFacts
	var failure string
	switch result := cloned.GetResult().(type) {
	case *linkv1.RepositoryCloned_Facts:
		if result == nil || result.Facts == nil {
			return nil
		}
		reported = result.Facts
	case *linkv1.RepositoryCloned_Refusal:
		if result == nil {
			return nil
		}
		if failure = cloneReportFailure(result.Refusal); failure == "" {
			return nil
		}
	default:
		return nil
	}

	// Every write locks a repository before its set-up, so the repository is found and locked first.
	var repositoryID string
	err := tx.QueryRow(ctx, `
SELECT repository_id FROM repository_setups WHERE operation_id = $1 AND command_id = $2 AND machine_id = $3`,
		operationID, commandID, machineID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT FROM repositories WHERE id = $1 FOR UPDATE", repositoryID); err != nil {
		return err
	}
	// A clone whose outcome became unknown still applies its late report, as a creation does.
	var name, root string
	var choice setupChoice
	var permission int32
	err = tx.QueryRow(ctx, `
SELECT repository_id, requested_name, expected_root, harness, model_id, effort_id, permission_level
FROM repository_setups
WHERE operation_id = $1 AND command_id = $2 AND machine_id = $3
  AND (state = 'cloning' OR failure = 'unknown')
FOR UPDATE`, operationID, commandID, machineID).Scan(&repositoryID, &name, &root,
		&choice.harness, &choice.modelID, &choice.effortID, &permission)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	choice.permission = webv1.PermissionLevel(permission)
	if failure != "" {
		return failSetup(ctx, tx, repositoryID, failure)
	}
	facts := cloneFolderFacts(reported, name, root)
	if facts == nil {
		return failSetup(ctx, tx, repositoryID, "path_not_usable")
	}
	// A clone is attached only with its mark (issue 1718). A clone whose mark could not be written
	// fails as a folder that cannot be read.
	mark := reportedAttachmentMark(reported)
	if mark == "" {
		return failSetup(ctx, tx, repositoryID, "not_readable")
	}

	var owner string
	err = tx.QueryRow(ctx, `
SELECT repository_id FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2`,
		machineID, facts.GetResolvedPath()).Scan(&owner)
	switch {
	case err == nil:
		// The owner saved the path for a repository before the clone's report arrived.
		return failSetup(ctx, tx, repositoryID, "name_exists")
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	folderID, err := store.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, attachment_mark)
VALUES ($1, $2, $3, $4, $5, $6)`, folderID, repositoryID, machineID, facts.GetResolvedPath(), facts.FirstCommit, mark); err != nil {
		return err
	}
	// A tracked repository learns its main branch and first commit from its first clone.
	if _, err := tx.Exec(ctx, `
UPDATE repositories
SET main_branch = CASE WHEN main_branch = '' THEN $2 ELSE main_branch END,
    first_commit = COALESCE(first_commit, $3)
WHERE id = $1`, repositoryID, facts.GetMainBranch(), facts.FirstCommit); err != nil {
		return err
	}
	if err := recordRepository(ctx, tx, repositoryID); err != nil {
		return err
	}
	started, err := s.startSetupAgent(ctx, tx, repositoryID, machineID, choice)
	if err != nil {
		return err
	}
	if !started {
		// The folder stays stored, and the set-up says why the repository has no agent.
		return failSetup(ctx, tx, repositoryID, "agent_refused")
	}
	_, err = tx.Exec(ctx, "DELETE FROM repository_setups WHERE repository_id = $1", repositoryID)
	return err
}

// cloneFolderFacts accepts the facts of a clone only for the folder that the set-up named.
func cloneFolderFacts(facts *linkv1.FolderFacts, name, root string) *webv1.FolderFacts {
	if !reportedCreationPath(facts.GetResolvedPath(), root, name) || facts.GetName() != name ||
		facts.GetMainBranch() == "" {
		return nil
	}
	return translateFolderFacts(facts)
}

func cloneReportFailure(refusal linkv1.CloneRefusal) string {
	switch refusal {
	case linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS:
		return "name_exists"
	case linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE:
		return "path_not_usable"
	case linkv1.CloneRefusal_CLONE_REFUSAL_NOT_READABLE:
		return "not_readable"
	case linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED:
		return "clone_failed"
	case linkv1.CloneRefusal_CLONE_REFUSAL_TIMED_OUT:
		return "timed_out"
	default:
		return ""
	}
}
