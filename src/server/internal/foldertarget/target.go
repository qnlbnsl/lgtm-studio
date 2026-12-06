// Package foldertarget names the folder that a command to a machine uses, so that the client
// checks it before it runs or writes there (issue 1718). An attached folder is identified by its
// Git information, as the owner decided on 2026-12-06 (issue 2033): its resolved path on the
// machine and the first commit of the repository that it holds.
package foldertarget

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The client's sentences of an attached folder that it refused, one for each fault (issue 2033).
const (
	FolderGoneSentence       = "The folder at this path is gone."
	NotGitRepositorySentence = "The folder at this path is not a Git repository."
	OtherRepositorySentence  = "The folder at this path holds another repository."
)

// Sentence returns detail when it is one of the client's sentences of a refused folder, and
// otherwise fallback, so that a machine's text never reaches the owner unchecked.
func Sentence(detail, fallback string) string {
	switch detail {
	case FolderGoneSentence, NotGitRepositorySentence, OtherRepositorySentence:
		return detail
	}
	return fallback
}

// Querier reads one row.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Attached names the attached folder of the row folderID by the first commit that the server
// stored for it, which is absent for a folder that had no commit when it was attached.
func Attached(folderID string, firstCommit *string) *linkv1.FolderTarget {
	target := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: folderID}
	if firstCommit != nil {
		stored := *firstCommit
		target.FirstCommit = &stored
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
	if target.FirstCommit != nil {
		first := target.GetFirstCommit()
		copied.FirstCommit = &first
	}
	return copied
}

// AttachedAt names the attached folder that the server holds for the machine at the resolved path,
// or nil when it holds none there.
func AttachedAt(ctx context.Context, q Querier, machineID, path string) (*linkv1.FolderTarget, error) {
	var folderID string
	var first *string
	err := q.QueryRow(ctx, `
SELECT id, first_commit FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1`,
		machineID, path).Scan(&folderID, &first)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return Attached(folderID, first), nil
}

// ForPath names the folder at path on a machine for a command that can run in either kind: the
// attached folder there by its first commit, or an agent's worktree there. A path that the server
// knows as neither gets no target, which the client refuses.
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
