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

// Attached names an attached folder by the attachment mark that the server stored for it. A folder
// that the server holds without a mark, because it was attached before the mark existed, is named
// for adoption: its client adopts the folder's mark and reports it, and the server stores it once.
func Attached(mark *string) *linkv1.FolderTarget {
	if mark == nil {
		return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK}
	}
	stored := *mark
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &stored}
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
	copied := &linkv1.FolderTarget{Kind: target.GetKind()}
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
	var attached, worktree bool
	var mark *string
	err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2),
    (SELECT attachment_mark FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1),
    EXISTS (SELECT FROM agents WHERE machine_id = $1 AND worktree_path = $2)`, machineID, path).Scan(&attached, &mark, &worktree)
	switch {
	case err != nil:
		return nil, err
	case attached:
		return Attached(mark), nil
	case worktree:
		return Worktree(), nil
	}
	return nil, nil
}
