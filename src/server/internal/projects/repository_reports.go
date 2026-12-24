package projects

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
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
	var plan, saved []byte
	var probe bool
	var remote int64
	var retentionStartedAt *time.Time
	err := tx.QueryRow(ctx, `
SELECT state, requested_name, expected_root, retention_started_at,creation_plan,creation_probe,creation_remote,creation_saved
FROM folder_operations
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND kind = 'create'
FOR UPDATE`, id, commandID, machineID).Scan(&state, &name, &root, &retentionStartedAt, &plan, &probe, &remote, &saved)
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
	var response webv1.CreateRepositoryResponse
	var roots []string
	facts := creationFolderFacts(reported, name, root)
	if plan != nil {
		var setup webv1.RepositoryCreation
		if err := proto.Unmarshal(plan, &setup); err != nil {
			return err
		}
		if !made.Available {
			// Even an attachment refusal cannot give a created folder's remote away.
			if _, err := tx.Exec(ctx, "UPDATE folder_operations SET creation_has_folder=true WHERE id=$1", id); err != nil {
				return err
			}
			facts, roots = reviewedCreationFacts(reported, name, root, &setup)
		}
		if !probe && (made.Available || setup.CreateRemote != (remote > 0)) || made.PublicationFailed && (!setup.Publish || probe) {
			facts = nil
		}
		if facts != nil {
			response.Destination = facts.ResolvedPath
			response.FolderCreated = !made.Available
			response.PublicationFailed = made.PublicationFailed
			if remote > 0 {
				response.RemoteCreated = setup.Owner + "/" + name
			}
			if probe {
				reply, err := proto.Marshal(&response)
				if err != nil {
					return err
				}
				return finishRepositoryOperation(ctx, tx, id, "succeeded", reply, nil)
			}
			response.Published = setup.Publish && !made.PublicationFailed
		}
	} else if made.Available || made.PublicationFailed {
		facts = nil
	}
	if facts == nil {
		failure = "path_not_usable"
		return finishRepositoryOperation(ctx, tx, id, "failed", nil, &failure)
	}
	if saved != nil {
		// A publication report can only advance the original receipt.
		var original webv1.CreateRepositoryResponse
		if proto.Unmarshal(saved, &original) != nil || original.Repository.GetFirstCommit() != facts.GetFirstCommit() || original.Destination != facts.ResolvedPath {
			return errInvalidFolderReply
		}
		original.Published, original.PublicationFailed = response.Published, response.PublicationFailed
		return saveCreation(ctx, tx, id, &original)
	}
	added, err := s.attachRepository(ctx, tx, machineID, nil, facts, roots)
	if refusal, ok := err.(attachmentRefusal); ok {
		failure = string(refusal)
		return finishRepositoryOperation(ctx, tx, id, "failed", nil, &failure)
	}
	if err != nil {
		return err
	}
	response.Repository = added.GetRepository()
	response.Folder = added.GetFolder()
	return saveCreation(ctx, tx, id, &response)
}

func saveCreation(ctx context.Context, tx *store.Tx, id string, response *webv1.CreateRepositoryResponse) error {
	reply, err := proto.Marshal(response)
	if err != nil {
		return errInvalidFolderReply
	}
	if response.PublicationFailed || response.Published {
		if _, err := tx.Exec(ctx, "UPDATE folder_operations SET creation_saved=$2 WHERE id=$1", id, reply); err != nil {
			return err
		}
	}
	return finishRepositoryOperation(ctx, tx, id, "succeeded", reply, nil)
}

func creationFolderFacts(facts *linkv1.FolderFacts, name, root string) *webv1.FolderFacts {
	if !reportedCreationPath(facts.GetResolvedPath(), root, name) || facts.GetName() != name ||
		facts.GetMainBranch() != "main" || facts.GetCheckedOutBranch() != "main" ||
		!facts.GetClean() || facts.Remote != nil || facts.FirstCommit != nil || facts.CurrentCommit != nil ||
		facts.GetRemoteOmitted() || len(facts.GetRootCommits()) > 0 || facts.GetRootsUnknown() {
		return nil
	}
	translated, _ := translateFolderFacts(facts)
	return translated
}

// A home-relative workspace is expanded by the authenticated runner. Its reported folder must
// still be a direct child of the workspace, with the relative components requested by the owner.
func reportedCreationPath(resolved, root, name string) bool {
	if !runnerpath.CleanAbsolute(resolved) || runnerpath.Base(resolved) != name {
		return false
	}
	if root == "~" {
		return true
	}
	if relative, ok := strings.CutPrefix(root, "~/"); ok {
		parent := runnerpath.Dir(resolved)
		if runnerpath.Windows(resolved) {
			parent = strings.ReplaceAll(parent, "\\", "/")
		}
		return strings.HasSuffix(parent, "/"+relative)
	}
	return runnerpath.Dir(resolved) == root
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
	var harness *string
	var permission *int32
	err = tx.QueryRow(ctx, `
SELECT repository_id, requested_name, expected_root, harness, model_id, effort_id, permission_level
FROM repository_setups
WHERE operation_id = $1 AND command_id = $2 AND machine_id = $3
  AND (state = 'cloning' OR failure = 'unknown')
FOR UPDATE`, operationID, commandID, machineID).Scan(&repositoryID, &name, &root,
		&harness, &choice.modelID, &choice.effortID, &permission)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// A set-up without an agent stores no harness and no level. The constraint of migration 24 keeps
	// the two absent together.
	if harness != nil && permission != nil {
		choice.harness, choice.permission = *harness, webv1.PermissionLevel(*permission)
	}
	if failure != "" {
		return failSetup(ctx, tx, repositoryID, failure)
	}
	facts, roots := cloneFolderFacts(reported, name, root)
	if facts == nil {
		return failSetup(ctx, tx, repositoryID, "path_not_usable")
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
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, root_commits)
VALUES ($1, $2, $3, $4, $5, $6)`, folderID, repositoryID, machineID, facts.GetResolvedPath(), facts.FirstCommit, rootsColumn(roots)); err != nil {
		return err
	}
	// A tracked repository learns its main branch from its first clone, and its roots under the
	// rule of identity (issue 2033).
	if _, err := tx.Exec(ctx, `
UPDATE repositories SET main_branch = CASE WHEN main_branch = '' THEN $2 ELSE main_branch END
WHERE id = $1`, repositoryID, facts.GetMainBranch()); err != nil {
		return err
	}
	if err := foldertarget.RecordRoots(ctx, tx, folderID, roots); err != nil {
		return err
	}
	if err := recordRepository(ctx, tx, repositoryID); err != nil {
		return err
	}
	// A clone without an agent ends here, and the person starts the repository's agent later.
	if harness == nil {
		_, err = tx.Exec(ctx, "DELETE FROM repository_setups WHERE repository_id = $1", repositoryID)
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

// cloneFolderFacts accepts the facts of a clone only for the folder that the set-up named, with
// the roots of its history.
func cloneFolderFacts(facts *linkv1.FolderFacts, name, root string) (*webv1.FolderFacts, []string) {
	if !reportedCreationPath(facts.GetResolvedPath(), root, name) || facts.GetName() != name ||
		facts.GetMainBranch() == "" {
		return nil, nil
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
	case linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_MISSING:
		return "parent_missing"
	case linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE:
		return "parent_not_writable"
	default:
		return ""
	}
}

func reviewedCreationFacts(f *linkv1.FolderFacts, name, root string, setup *webv1.RepositoryCreation) (*webv1.FolderFacts, []string) {
	facts, roots := translateFolderFacts(f)
	if facts == nil || !reportedCreationPath(f.ResolvedPath, root, name) || f.Name != name || f.MainBranch != "main" || f.GetCheckedOutBranch() != "main" ||
		f.RemoteOmitted || f.RootsUnknown || f.GetRemote() != creationSeed(setup, name, 0, false).Origin || !f.Clean {
		return nil, nil
	}
	if len(setup.Files) > 0 {
		if len(roots) != 1 || roots[0] != f.GetCurrentCommit() || roots[0] != f.GetFirstCommit() {
			return nil, nil
		}
	} else if len(roots) > 0 || f.FirstCommit != nil || f.CurrentCommit != nil {
		return nil, nil
	}
	return facts, roots
}
