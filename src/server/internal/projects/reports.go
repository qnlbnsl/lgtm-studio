package projects

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const maxResolvedPathBytes = 8192

var errInvalidFolderReply = store.NewDomainError(messageProjectInternal)

// ApplyFolderSeen applies a report in Link's write under the authenticated machine lock.
func (s *Service) ApplyFolderSeen(ctx context.Context, tx *store.Tx, machineID string, seen *linkv1.FolderSeen) error {
	if !projectID.MatchString(seen.GetOperationId()) || !projectID.MatchString(seen.GetCommandId()) {
		return nil
	}
	var facts *webv1.FolderFacts
	var roots []string
	var failure string
	switch result := seen.GetResult().(type) {
	case *linkv1.FolderSeen_Facts:
		if result == nil {
			return nil
		}
		facts, roots = translateFolderFacts(result.Facts)
		if facts == nil {
			return nil
		}
	case *linkv1.FolderSeen_Refusal:
		if result == nil {
			return nil
		}
		failure = folderReportFailure(result.Refusal)
		if failure == "" {
			return nil
		}
	default:
		return nil
	}

	var id, kind string
	var targetID *string
	err := tx.QueryRow(ctx, `
SELECT id, kind, target_repository_id FROM folder_operations
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND state = 'open'
  AND kind IN ('inspect', 'add')
FOR UPDATE`, seen.GetOperationId(), seen.GetCommandId(), machineID).Scan(&id, &kind, &targetID)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	// The operation settles in this write, so its command keeps the typed path no longer. Issue 1677.
	if err := forgetTypedPath(ctx, tx, machineID, seen.GetCommandId()); err != nil {
		return err
	}
	if failure != "" {
		_, err := tx.Exec(ctx, `UPDATE folder_operations SET state = 'failed', reply = NULL, failure = $2 WHERE id = $1`, id, failure)
		return err
	}

	var response proto.Message
	switch kind {
	case "inspect":
		// An inspection that reached a saved folder, through any spelling of its path, is compared
		// with the repository that the server holds there (issue 2033).
		same, err := savedFolderHolds(ctx, tx, machineID, facts, roots)
		if err != nil {
			return err
		}
		if !same {
			_, err := tx.Exec(ctx, `UPDATE folder_operations SET state = 'failed', reply = NULL, failure = $2 WHERE id = $1`, id, string(otherRepository))
			return err
		}
		response = &webv1.InspectFolderResponse{Facts: facts}
	case "add":
		add, err := s.attachRepository(ctx, tx, machineID, targetID, facts, roots)
		if refusal, ok := err.(attachmentRefusal); ok {
			_, err := tx.Exec(ctx, `UPDATE folder_operations SET state = 'failed', reply = NULL, failure = $2 WHERE id = $1`, id, string(refusal))
			return err
		}
		if err != nil {
			return err
		}
		response = add
	default:
		return errInvalidFolderReply
	}
	reply, err := proto.Marshal(response)
	if err != nil {
		return errInvalidFolderReply
	}
	_, err = tx.Exec(ctx, `UPDATE folder_operations SET state = 'succeeded', reply = $2, failure = NULL WHERE id = $1`, id, reply)
	return err
}

// SettleCommand records the outcome of a folder command that still awaits a valid report.
func (s *Service) SettleCommand(ctx context.Context, tx *store.Tx, machineID, commandID, outcome string) error {
	var failure string
	switch outcome {
	case "done", "failed", "history_restored":
		failure = "no_answer"
	case "expired", "unsupported":
		failure = "not_taken"
	case "interrupted", "timed_out":
		failure = "unknown"
	case "removed":
		failure = "machine_removed"
	default:
		return nil
	}
	_, err := tx.Exec(ctx, `
UPDATE folder_operations SET state = 'failed', reply = NULL, failure = $3
WHERE machine_id = $1 AND command_id = $2 AND state = 'open'
  AND kind IN ('inspect', 'add')`, machineID, commandID, failure)
	return err
}

func folderReportFailure(refusal linkv1.FolderRefusal) string {
	switch refusal {
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND:
		return "not_found"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER:
		return "not_a_folder"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY:
		return "not_a_git_repository"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_BUSY:
		return "repository_busy"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE:
		return "not_readable"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE:
		return "path_not_usable"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY:
		return string(otherRepository)
	default:
		return ""
	}
}

// translateFolderFacts checks a folder report and returns its facts for the website, with the root
// commits that identify its repository (issue 2033). The roots are nil when the folder has no commit
// or its history is shallow. A report that is not valid returns nil facts.
func translateFolderFacts(facts *linkv1.FolderFacts) (*webv1.FolderFacts, []string) {
	if facts == nil {
		return nil, nil
	}
	roots, valid := foldertarget.ReportedRoots(facts)
	if !valid {
		return nil, nil
	}
	resolved := facts.GetResolvedPath()
	if len(resolved) > maxResolvedPathBytes || !runnerpath.CleanAbsolute(resolved) || !validFolderFactText(resolved) ||
		facts.GetName() != runnerpath.Base(resolved) || !validFolderFactText(facts.GetMainBranch()) ||
		(facts.CheckedOutBranch != nil && !validFolderFactText(*facts.CheckedOutBranch)) ||
		(facts.FirstCommit != nil && !validFolderFactText(*facts.FirstCommit)) ||
		(facts.CurrentCommit != nil && !validFolderFactText(*facts.CurrentCommit)) {
		return nil, nil
	}
	if facts.Remote != nil {
		if _, valid := normalizeOrigin(*facts.Remote); facts.GetRemoteOmitted() || !valid {
			return nil, nil
		}
	}
	return &webv1.FolderFacts{
		ResolvedPath:     resolved,
		Name:             facts.GetName(),
		MainBranch:       facts.GetMainBranch(),
		CheckedOutBranch: facts.CheckedOutBranch,
		Remote:           facts.Remote,
		FirstCommit:      facts.FirstCommit,
		Clean:            facts.GetClean(),
		RemoteOmitted:    facts.GetRemoteOmitted(),
		CurrentCommit:    facts.CurrentCommit,
	}, roots
}

// savedFolderHolds applies the rule of identity to the folder that the server holds for the machine
// at the reported resolved path, and is true when it holds none there (issue 2033). A folder that
// the rule accepts records the reported roots and remote, as Add does.
func savedFolderHolds(ctx context.Context, tx *store.Tx, machineID string, facts *webv1.FolderFacts, roots []string) (bool, error) {
	var folderID, repositoryID string
	var stored []string
	err := tx.QueryRow(ctx, `
SELECT id, repository_id, root_commits FROM repository_folders
WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1`, machineID, facts.GetResolvedPath()).Scan(&folderID, &repositoryID, &stored)
	if err == pgx.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !foldertarget.SharesRoot(stored, roots) {
		return false, nil
	}
	err = recordFolderReport(ctx, tx, folderID, repositoryID, facts, roots)
	if errors.Is(err, foldertarget.ErrDisjoint) {
		return false, nil
	}
	return err == nil, err
}

// recordFolderReport records what a folder that the rule of identity accepted now reports: its root
// commits in the folder's row, from which the repository's set is derived (rule 3), and its remote
// when the folder names a usable one that differs from the stored one (rule 5). The remote is never
// compared. A folder whose roots, read under the locks, share none with the report is refused with
// foldertarget.ErrDisjoint before anything changes.
func recordFolderReport(ctx context.Context, tx *store.Tx, folderID, repositoryID string, facts *webv1.FolderFacts, roots []string) error {
	if err := foldertarget.RecordRoots(ctx, tx, folderID, roots); err != nil {
		return err
	}
	if facts.Remote == nil {
		return nil
	}
	var stored *string
	if err := tx.QueryRow(ctx, `SELECT remote FROM repositories WHERE id = $1`, repositoryID).Scan(&stored); err != nil {
		return err
	}
	reported, _ := normalizeOrigin(*facts.Remote)
	if stored != nil {
		if saved, valid := normalizeOrigin(*stored); valid && saved == reported {
			return nil
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE repositories SET remote = $2, remote_omitted = false WHERE id = $1`,
		repositoryID, *facts.Remote); err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "repositories", Key: repositoryID, Change: store.Saved})
}

func validFolderFactText(value string) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// attachRepository reuses or saves a checkout while Link holds the reporting machine lock. A saved
// folder is reused only when the rule of identity accepts its reported roots (issue 2033); a folder
// at the path that holds another repository is refused, and the owner attaches it again by removing
// its repository and adding it. A reused folder records its reported roots and remote. A new path
// joins a chosen repository under the same rule, compared with the repository's roots.
func (s *Service) attachRepository(ctx context.Context, tx *store.Tx, machineID string, targetID *string, facts *webv1.FolderFacts, roots []string) (*webv1.AddRepositoryResponse, error) {
	folder := &webv1.RepositoryFolder{RunnerId: machineID, ResolvedPath: facts.GetResolvedPath()}
	var repositoryID string
	var stored []string
	err := tx.QueryRow(ctx, `
SELECT id, repository_id, root_commits FROM repository_folders
WHERE machine_id = $1 AND resolved_path = $2`, machineID, folder.ResolvedPath).Scan(&folder.Id, &repositoryID, &stored)
	if err != nil && err != pgx.ErrNoRows {
		return nil, err
	}
	saved := err == nil

	if targetID != nil {
		// Lock the explicit target before deciding path ownership so that an unknown
		// target gets the same refusal for either path state.
		var targetRoots []string
		err := tx.QueryRow(ctx, `
SELECT root_commits FROM repositories WHERE id = $1 AND NOT removed FOR UPDATE`, *targetID).Scan(&targetRoots)
		if err == pgx.ErrNoRows {
			return nil, repositoryNotFound
		}
		if err != nil {
			return nil, err
		}
		if saved && repositoryID != *targetID {
			return nil, folderOwnedElsewhere
		}
		if !saved && !foldertarget.SharesRoot(targetRoots, roots) {
			return nil, repositoryMismatch
		}
		repositoryID = *targetID
	}

	if saved {
		if !foldertarget.SharesRoot(stored, roots) {
			return nil, otherRepository
		}
		err := recordFolderReport(ctx, tx, folder.Id, repositoryID, facts, roots)
		if errors.Is(err, foldertarget.ErrDisjoint) {
			return nil, otherRepository
		}
		if err != nil {
			return nil, err
		}
	}
	if !saved {
		if targetID == nil {
			repositoryID, err = insertRepository(ctx, tx, facts, roots)
			if err != nil {
				return nil, err
			}
		}
		folder.Id, err = store.NewID()
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, root_commits)
VALUES ($1, $2, $3, $4, $5, $6)`, folder.Id, repositoryID, folder.RunnerId, folder.ResolvedPath, facts.FirstCommit, rootsColumn(roots))
		if err != nil {
			return nil, err
		}
		if targetID != nil {
			// A tracked repository learns its main branch from its first checkout, as it does from
			// its first clone. Without the main branch, a merge into it would not wait for the
			// owner. The repository learns its roots and remote under the rule of identity.
			if _, err := tx.Exec(ctx, `
UPDATE repositories SET main_branch = CASE WHEN main_branch = '' THEN $2 ELSE main_branch END
WHERE id = $1`, repositoryID, facts.GetMainBranch()); err != nil {
				return nil, err
			}
			if err := recordFolderReport(ctx, tx, folder.Id, repositoryID, facts, roots); err != nil {
				return nil, err
			}
		}
		change := store.ChangeRef{Topic: "repositories", Key: repositoryID, Change: store.Saved}
		if link.UseFeedRefresh(ctx) {
			change.Key = repositoryRefreshKey
			err = tx.RecordOnce(change)
		} else {
			err = tx.Record(change)
		}
		if err != nil {
			return nil, err
		}
	}

	repository, found, err := loadRepository(ctx, tx, repositoryID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errInvalidFolderReply
	}
	return &webv1.AddRepositoryResponse{Repository: repository, Folder: folder}, nil
}

// rootsColumn returns roots for a column of root commits, which holds an empty set for none.
func rootsColumn(roots []string) []string {
	if roots == nil {
		return []string{}
	}
	return roots
}
