// Package foldertarget names the folder that a command to a machine uses, so that the client
// checks it before it runs or writes there (issue 1718).
package foldertarget

import (
	"context"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Querier reads one row.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Attached names the attached folder of the row folderID by the attachment mark that the server
// stored for it. A folder that the server holds without a mark, because it was attached before the
// mark existed, is named for adoption: its client offers the folder's mark for the row with
// AdoptAttachmentMark, and the server stores it only while the row holds none.
func Attached(folderID string, mark *string) *linkv1.FolderTarget {
	if mark == nil {
		return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK, FolderId: folderID}
	}
	stored := *mark
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &stored, FolderId: folderID}
}

// Workspace names the machine's workspace folder, which only the terminal of a machine uses.
func Workspace() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE}
}

// Worktree names a worktree that the client made for an agent.
func Worktree() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
}

// Copy copies a target for the clean copy of a command. Nil stays nil.
func Copy(target *linkv1.FolderTarget) *linkv1.FolderTarget {
	if target == nil {
		return nil
	}
	copied := &linkv1.FolderTarget{Kind: target.GetKind(), FolderId: target.GetFolderId()}
	if target.AttachmentMark != nil {
		mark := target.GetAttachmentMark()
		copied.AttachmentMark = &mark
	}
	return copied
}

// ForPath names the folder at path on a machine for a command that can run in either kind: the
// attached folder there by its mark, or an agent's worktree there. A path that the server knows as
// neither gets no target, which the client refuses.
func ForPath(ctx context.Context, q Querier, machineID, path string) (*linkv1.FolderTarget, error) {
	var worktree bool
	var folderID, mark *string
	err := q.QueryRow(ctx, `
SELECT (SELECT id FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1),
    (SELECT attachment_mark FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1),
    EXISTS (SELECT FROM agents WHERE machine_id = $1 AND worktree_path = $2)`, machineID, path).Scan(&folderID, &mark, &worktree)
	switch {
	case err != nil:
		return nil, err
	case folderID != nil:
		return Attached(*folderID, mark), nil
	case worktree:
		return Worktree(), nil
	}
	return nil, nil
}
