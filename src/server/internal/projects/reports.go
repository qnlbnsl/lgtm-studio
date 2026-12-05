package projects

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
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
	var failure, mark string
	switch result := seen.GetResult().(type) {
	case *linkv1.FolderSeen_Facts:
		if result == nil {
			return nil
		}
		facts = translateFolderFacts(result.Facts)
		if facts == nil {
			return nil
		}
		mark = reportedAttachmentMark(result.Facts)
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
		response = &webv1.InspectFolderResponse{Facts: facts}
	case "add":
		if mark == "" {
			// A folder is attached only with its mark, which every start in it names (issue 1718).
			_, err := tx.Exec(ctx, `UPDATE folder_operations SET state = 'failed', reply = NULL, failure = 'folder_not_marked' WHERE id = $1`, id)
			return err
		}
		add, err := s.attachRepository(ctx, tx, machineID, targetID, facts, mark)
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
	case linkv1.FolderRefusal_FOLDER_REFUSAL_FOLDER_CHANGED:
		return "folder_changed"
	case linkv1.FolderRefusal_FOLDER_REFUSAL_GIT_FOLDER_TRACKABLE:
		return "git_folder_trackable"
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

// reportedAttachmentMark returns the attachment mark of reported facts, or an empty string when
// the facts hold none or one of another form (issue 1718).
func reportedAttachmentMark(facts *linkv1.FolderFacts) string {
	mark := facts.GetAttachmentMark()
	if len(mark) != 32 || strings.Trim(mark, "0123456789abcdef") != "" {
		return ""
	}
	return mark
}

func validFolderFactText(value string) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// attachRepository reuses or saves a checkout while Link holds the reporting machine lock. A new
// folder keeps the attachment mark of this report. A saved folder keeps the mark that the server
// stored, and a report with another mark is refused as a changed folder; a folder that is meant to
// be replaced is removed with its repository and added again. A saved folder without a mark, which
// was attached before the mark existed, adopts the reported mark once (issue 1718).
func (s *Service) attachRepository(ctx context.Context, tx *store.Tx, machineID string, targetID *string, facts *webv1.FolderFacts, mark string) (*webv1.AddRepositoryResponse, error) {
	folder := &webv1.RepositoryFolder{ClientId: machineID, ResolvedPath: facts.GetResolvedPath()}
	var repositoryID string
	var stored *string
	err := tx.QueryRow(ctx, `
SELECT id, repository_id, attachment_mark FROM repository_folders
WHERE machine_id = $1 AND resolved_path = $2`, machineID, folder.ResolvedPath).Scan(&folder.Id, &repositoryID, &stored)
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

	// A saved folder is added again only with the mark that the server holds. A folder held without
	// a mark takes one only through AdoptAttachmentMark for its row, before its client reports, so a
	// report by path alone adopts nothing (issue 1718).
	if saved && (stored == nil || *stored != mark) {
		return nil, folderChanged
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
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, attachment_mark)
VALUES ($1, $2, $3, $4, $5, $6)`, folder.Id, repositoryID, folder.ClientId, folder.ResolvedPath, facts.FirstCommit, mark)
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

// errMarkRefused refuses an offered attachment mark (issue 1718).
var errMarkRefused = connect.NewError(connect.CodeFailedPrecondition,
	errors.New("The folder at this path is not the folder that was attached."))

// AdoptAttachmentMark stores the mark that a machine's client offers for the attachment row that a
// command named, under Link's write and the authenticated machine lock (issue 1718). The row must
// belong to the machine and lie at the offered path. A row without a mark takes the offered mark,
// and the adoption is logged. A row with the same mark accepts it again. A row with another mark,
// or any other row, refuses it, so a folder that replaced the attached one between two commands
// never takes the attachment.
func (s *Service) AdoptAttachmentMark(ctx context.Context, tx *store.Tx, machineID string, offer *linkv1.AdoptAttachmentMarkRequest) error {
	mark := offer.GetAttachmentMark()
	if reportedAttachmentMark(&linkv1.FolderFacts{AttachmentMark: &mark}) == "" {
		return errMarkRefused
	}
	var resolved string
	var stored *string
	err := tx.QueryRow(ctx, `
SELECT resolved_path, attachment_mark FROM repository_folders WHERE id = $1 AND machine_id = $2 FOR UPDATE`,
		offer.GetFolderId(), machineID).Scan(&resolved, &stored)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errMarkRefused
	case err != nil:
		return err
	case resolved != offer.GetResolvedPath():
		return errMarkRefused
	case stored != nil && *stored == mark:
		return nil
	case stored != nil:
		return errMarkRefused
	}
	if _, err := tx.Exec(ctx, `
UPDATE repository_folders SET attachment_mark = $2 WHERE id = $1 AND attachment_mark IS NULL`, offer.GetFolderId(), mark); err != nil {
		return err
	}
	slog.InfoContext(ctx, "A folder attached before its mark adopted the mark that its machine offered.",
		"folder_id", offer.GetFolderId(), "machine_id", machineID)
	return nil
}
