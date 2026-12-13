package link

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/clientpath"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of the reports of the guided first run of 2026-12-07.
const (
	// firstRunPageLimit bounds the pages of one FolderScanned or ChildrenListed report. A scan
	// reports at most 500 repositories and a list at most 1,000 folders, and every page holds at
	// least one entry.
	firstRunPageLimit = 1_000
	// scannedRepositoryLimit is the most repositories that one scan reports.
	scannedRepositoryLimit = 500
	// childFolderLimit is the most child folders that one list reports.
	childFolderLimit = 1_000
	// childNameLimit is the most bytes of a child folder's name.
	childNameLimit = 255
	// signingKeyLimit is the most bytes of the public half of a signing key.
	signingKeyLimit = 1_024
)

// firstRunReportKind selects the route of a report of the guided first run with a valid shape, or
// "".
func firstRunReportKind(event *linkv1.Event) ReportKind {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_FolderScanned:
		if report != nil && validFolderScanned(report.FolderScanned) {
			return ReportFolderScanned
		}
	case *linkv1.Event_ChildrenListed:
		if report != nil && validChildrenListed(report.ChildrenListed) {
			return ReportChildrenListed
		}
	case *linkv1.Event_SigningKeyMade:
		if report != nil && validSigningKeyMade(report.SigningKeyMade) {
			return ReportSigningKeyMade
		}
	}
	return ""
}

// validFolderPage checks the fields that FolderScanned and ChildrenListed share. A refusal is the
// single page without a resolved path, and a scanned folder has a clean absolute resolved path.
func validFolderPage(operationID, commandID string, page, pages uint32, resolved string, refusal linkv1.FolderRefusal, entries int, cut bool) bool {
	if !runUUID.MatchString(operationID) || !runUUID.MatchString(commandID) ||
		pages == 0 || pages > firstRunPageLimit || page >= pages {
		return false
	}
	switch refusal {
	case linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED:
		return validResolvedPath(resolved)
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND, linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER, linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE,
		linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE:
		return pages == 1 && resolved == "" && entries == 0 && !cut
	default:
		return false
	}
}

// validFolderScanned checks one page of a scan. Each repository has a clean absolute path, the
// name of its last component, and short optional text for its branch and remote. A refusal counts
// no worktrees.
func validFolderScanned(report *linkv1.FolderScanned) bool {
	if report == nil || len(report.GetRepositories()) > scannedRepositoryLimit ||
		report.GetRefusal() != linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED && report.GetWorktreesLeftOut() != 0 ||
		!validFolderPage(report.GetOperationId(), report.GetCommandId(), report.GetPage(), report.GetPages(),
			report.GetResolvedPath(), report.GetRefusal(), len(report.GetRepositories()), report.GetCut()) {
		return false
	}
	for _, repository := range report.GetRepositories() {
		if repository == nil || !validResolvedPath(repository.GetPath()) ||
			repository.GetName() != clientpath.Base(repository.GetPath()) ||
			!validOptionalReportText(repository.Branch, branchNameLimit) ||
			!validOptionalReportText(repository.Remote, cloneLinkLimit) {
			return false
		}
	}
	return true
}

// validChildrenListed checks one page of a list of child folders. Each name is one path component.
func validChildrenListed(report *linkv1.ChildrenListed) bool {
	if report == nil || len(report.GetFolders()) > childFolderLimit ||
		!validFolderPage(report.GetOperationId(), report.GetCommandId(), report.GetPage(), report.GetPages(),
			report.GetResolvedPath(), report.GetRefusal(), len(report.GetFolders()), report.GetCut()) {
		return false
	}
	for _, folder := range report.GetFolders() {
		name := folder.GetName()
		if folder == nil || !validRequiredReportText(name, childNameLimit) || name == "." || name == ".." ||
			strings.ContainsRune(name, '/') || clientpath.Windows(report.GetResolvedPath()) && !clientpath.WindowsName(name) {
			return false
		}
	}
	return true
}

// validSigningKeyMade checks the report of MakeSigningKey: the public half of an Ed25519 key in the
// OpenSSH form without a comment, or a known refusal.
func validSigningKeyMade(report *linkv1.SigningKeyMade) bool {
	if report == nil || !runUUID.MatchString(report.GetCommandId()) {
		return false
	}
	switch result := report.GetResult().(type) {
	case *linkv1.SigningKeyMade_PublicKey:
		return result != nil && ValidSigningKey(result.PublicKey)
	case *linkv1.SigningKeyMade_Refusal:
		return result != nil && result.Refusal >= linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_WRITABLE &&
			result.Refusal <= linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_FAILED
	default:
		return false
	}
}

// ValidSigningKey accepts "ssh-ed25519 <base64>" of at most 1,024 bytes, whose decoded blob names
// the same key type.
func ValidSigningKey(key string) bool {
	body, ok := strings.CutPrefix(key, "ssh-ed25519 ")
	if !ok || len(key) > signingKeyLimit || body == "" || strings.ContainsAny(body, " \t\r\n") {
		return false
	}
	blob, err := base64.StdEncoding.DecodeString(body)
	// The blob starts with the length of the type, four bytes, and the type itself.
	const keyType = "ssh-ed25519"
	return err == nil && len(blob) > 4+len(keyType) &&
		blob[0] == 0 && blob[1] == 0 && blob[2] == 0 && int(blob[3]) == len(keyType) && string(blob[4:4+len(keyType)]) == keyType
}

// PendingClone returns the link of the dispatched clone of this machine whose operation is
// operationID, so that GetPushToken can answer a clone that names no folder. Link holds the machine
// lock for this read. Any other operation is refused.
func PendingClone(ctx context.Context, tx *store.Tx, machineID, operationID string) (string, error) {
	rows, err := tx.Query(ctx, `
SELECT c.payload FROM link_commands c JOIN link_connections l
  ON l.machine_id = c.machine_id AND l.stream_id = c.sent_stream_id
WHERE c.machine_id = $1 AND c.action = 'clone_repository' AND c.dispatched
    AND c.outcome IS NULL AND c.staged_outcome IS NULL AND c.expires_at > clock_timestamp()`, machineID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cloneLink := ""
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return "", err
		}
		var command linkv1.Command
		if err := proto.Unmarshal(payload, &command); err != nil {
			return "", errStoredCommand
		}
		if clone := command.GetCloneRepository(); clone.GetOperationId() == operationID {
			cloneLink = clone.GetCloneLink()
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if cloneLink == "" {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("There is no active clone for this operation."))
	}
	return cloneLink, nil
}
