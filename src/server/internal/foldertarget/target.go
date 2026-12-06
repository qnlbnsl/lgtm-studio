// Package foldertarget names the folder that a command to a machine uses, so that the client
// checks it before it runs or writes there (issue 1718).
package foldertarget

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Querier reads one row.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Attached names the attached folder of the row folderID by the attachment mark that the server
// stored for it. A folder that the server holds without a mark is named without one, and its client
// refuses the command as it refuses a folder with another mark: the owner decided on 2026-12-05
// that no folder takes a mark after it was attached.
func Attached(folderID string, mark *string) *linkv1.FolderTarget {
	target := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: folderID}
	if mark != nil {
		stored := *mark
		target.AttachmentMark = &stored
	}
	return target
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

// AttachedAt names the attached folder that the server holds for the machine at the resolved path,
// or nil when it holds none there (issue 1977).
func AttachedAt(ctx context.Context, q Querier, machineID, path string) (*linkv1.FolderTarget, error) {
	var folderID string
	var mark *string
	err := q.QueryRow(ctx, `
SELECT id, attachment_mark FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1`,
		machineID, path).Scan(&folderID, &mark)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return Attached(folderID, mark), nil
}

// ForPath names the folder at path on a machine for a command that can run in either kind: the
// attached folder there by its mark, or an agent's worktree there. A path that the server knows as
// neither gets no target, which the client refuses.
func ForPath(ctx context.Context, q Querier, machineID, path string) (*linkv1.FolderTarget, error) {
	attached, err := AttachedAt(ctx, q, machineID, path)
	if attached != nil || err != nil {
		return attached, err
	}
	var worktree bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM agents WHERE machine_id = $1 AND worktree_path = $2)`,
		machineID, path).Scan(&worktree); err != nil || !worktree {
		return nil, err
	}
	return Worktree(), nil
}
