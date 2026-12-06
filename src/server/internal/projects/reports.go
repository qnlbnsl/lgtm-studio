package projects

import (
	"context"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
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
	var failure string
	switch result := seen.GetResult().(type) {
	case *linkv1.FolderSeen_Facts:
		if result == nil {
			return nil
		}
		facts = translateFolderFacts(result.Facts)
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
		same, err := savedFolderHolds(ctx, tx, machineID, facts)
		if err != nil {
			return err
		}
		if !same {
			_, err := tx.Exec(ctx, `UPDATE folder_operations SET state = 'failed', reply = NULL, failure = $2 WHERE id = $1`, id, string(otherRepository))
			return err
		}
		response = &webv1.InspectFolderResponse{Facts: facts}
	case "add":
		add, err := s.attachRepository(ctx, tx, machineID, targetID, facts, false)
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
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER:
		return "not_a_folder"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY:
		return "not_a_git_repository"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE:
		return "not_readable"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE:
		return "path_not_usable"
	default:
		return ""
	}
}

func translateFolderFacts(facts *linkv1.FolderFacts) *webv1.FolderFacts {
	if facts == nil {
		return nil
	}
	resolved := facts.GetResolvedPath()
	if len(resolved) > maxResolvedPathBytes || !path.IsAbs(resolved) ||
		path.Clean(resolved) != resolved || !validFolderFactText(resolved) ||
		facts.GetName() != path.Base(resolved) || !validFolderFactText(facts.GetMainBranch()) ||
		(facts.CheckedOutBranch != nil && !validFolderFactText(*facts.CheckedOutBranch)) ||
		(facts.FirstCommit != nil && !validFolderFactText(*facts.FirstCommit)) ||
		(facts.CurrentCommit != nil && !validFolderFactText(*facts.CurrentCommit)) {
		return nil
	}
	if facts.Remote != nil {
		if _, valid := normalizeOrigin(*facts.Remote); facts.GetRemoteOmitted() || !valid {
			return nil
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
	}
}

// savedFolderHolds says whether the folder that the server holds for the machine at the reported
// resolved path holds the reported repository, and is true when it holds none there (issue 2033).
func savedFolderHolds(ctx context.Context, tx *store.Tx, machineID string, facts *webv1.FolderFacts) (bool, error) {
	var stored, remote *string
	err := tx.QueryRow(ctx, `
SELECT f.first_commit, r.remote FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
WHERE f.machine_id = $1 AND f.resolved_path = $2 ORDER BY f.id LIMIT 1`, machineID, facts.GetResolvedPath()).Scan(&stored, &remote)
	if err == pgx.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return sameRepository(stored, remote, facts, false), nil
}

// sameRepository says whether reported facts describe the repository of a saved folder, whose
// stored first commit is stored and whose repository's remote is remote (issue 2033). The saved
// folder is identified by its resolved path, which the caller matched, its first commit and its
// remote. A stored first commit must be the reported one. A folder that had no commit when it was
// attached takes the first commit of its history. Two remotes must name the same repository; a
// folder without a remote, or a repository without one, is identified by its first commit alone.
// A fresh clone of the same repository at the same path is therefore the same folder.
//
// made is true for the report of a repository that the client made at the path. Such a report
// describes the new folder before its first commit, and it can arrive after the owner attached that
// folder with a commit, so its absent first commit says nothing against the stored one.
func sameRepository(stored, remote *string, facts *webv1.FolderFacts, made bool) bool {
	if stored != nil && facts.FirstCommit == nil && !made {
		return false
	}
	if stored != nil && facts.FirstCommit != nil && *facts.FirstCommit != *stored {
		return false
	}
	if remote != nil && facts.Remote != nil {
		saved, savedValid := normalizeOrigin(*remote)
		reported, reportedValid := normalizeOrigin(*facts.Remote)
		return savedValid && reportedValid && saved == reported
	}
	return true
}

func validFolderFactText(value string) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// attachRepository reuses or saves a checkout while Link holds the reporting machine lock. A saved
// folder is reused only when it holds the reported repository, which sameRepository decides from
// its first commit and its remote (issue 2033); a folder at the path that holds another repository
// is refused, and the owner attaches it again by removing its repository and adding it. A saved
// folder that had no commit when it was attached takes the reported first commit. made is true for
// the report of a repository that the client made, as sameRepository describes.
func (s *Service) attachRepository(ctx context.Context, tx *store.Tx, machineID string, targetID *string, facts *webv1.FolderFacts, made bool) (*webv1.AddRepositoryResponse, error) {
	folder := &webv1.RepositoryFolder{ClientId: machineID, ResolvedPath: facts.GetResolvedPath()}
	var repositoryID string
	var stored, remote *string
	err := tx.QueryRow(ctx, `
SELECT f.id, f.repository_id, f.first_commit, r.remote FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
WHERE f.machine_id = $1 AND f.resolved_path = $2`, machineID, folder.ResolvedPath).Scan(&folder.Id, &repositoryID, &stored, &remote)
	if err != nil && err != pgx.ErrNoRows {
		return nil, err
	}
	saved := err == nil

	if targetID != nil {
		// Lock the explicit target before deciding path ownership so that an unknown
		// target gets the same refusal for either path state.
		var target webv1.Repository
		err := tx.QueryRow(ctx, `
SELECT remote, first_commit, remote_omitted FROM repositories WHERE id = $1 AND NOT removed FOR UPDATE`, *targetID).
			Scan(&target.Remote, &target.FirstCommit, &target.RemoteOmitted)
		if err == pgx.ErrNoRows {
			return nil, repositoryNotFound
		}
		if err != nil {
			return nil, err
		}
		if saved && repositoryID != *targetID {
			return nil, folderOwnedElsewhere
		}
		if !saved && !repositoryMatchesFolder(&target, facts) {
			return nil, repositoryMismatch
		}
		repositoryID = *targetID
	}

	if saved && !sameRepository(stored, remote, facts, made) {
		return nil, otherRepository
	}
	if saved && stored == nil && facts.FirstCommit != nil {
		// The folder had no commit when it was attached, and its history now names its repository,
		// as the release of its lead records it.
		if _, err := tx.Exec(ctx, `UPDATE repository_folders SET first_commit = $2 WHERE id = $1 AND first_commit IS NULL`,
			folder.Id, *facts.FirstCommit); err != nil {
			return nil, err
		}
	}
	if !saved {
		if targetID == nil {
			repositoryID, err = insertRepository(ctx, tx, facts)
			if err != nil {
				return nil, err
			}
		}
		folder.Id, err = store.NewID()
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit)
VALUES ($1, $2, $3, $4, $5)`, folder.Id, repositoryID, folder.ClientId, folder.ResolvedPath, facts.FirstCommit)
		if err != nil {
			return nil, err
		}
		if targetID != nil {
			// A tracked repository learns its main branch and first commit from its first
			// checkout, as it does from its first clone. Without the main branch, a merge into
			// it would not wait for the owner.
			if _, err := tx.Exec(ctx, `
UPDATE repositories
SET main_branch = CASE WHEN main_branch = '' THEN $2 ELSE main_branch END,
    first_commit = COALESCE(first_commit, $3)
WHERE id = $1`, repositoryID, facts.GetMainBranch(), facts.FirstCommit); err != nil {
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
