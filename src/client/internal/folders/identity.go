package folders

import (
	"context"
	"errors"
	"slices"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// An attached folder is identified by its Git information, as the owner decided on 2026-12-06
// (issue 2033): its resolved path on the machine and the repository that it holds, which is its
// first commit. The client writes nothing into a folder to recognize it. A fresh clone of the same
// repository at the same path is the same folder.

// The sentences of a command that the check of its folder refused. Each error's text is its
// sentence.
const (
	FolderGoneSentence       = "The folder at this path is gone."
	NotGitRepositorySentence = "The folder at this path is not a Git repository."
	OtherRepositorySentence  = "The folder at this path holds another repository."
	noTargetSentence         = "The command does not say which folder it uses."
)

var (
	// ErrFolderGone refuses an attached folder whose path names no folder.
	ErrFolderGone = errors.New(FolderGoneSentence)
	// ErrNotGitRepository refuses an attached folder that is not the top of a Git working tree.
	ErrNotGitRepository = errors.New(NotGitRepositorySentence)
	// ErrOtherRepository refuses an attached folder whose history does not hold the first commit
	// that the server stored for it.
	ErrOtherRepository = errors.New(OtherRepositorySentence)
	// ErrNoTarget refuses a command that names no folder target or an invalid one.
	ErrNoTarget = errors.New(noTargetSentence)
)

// CheckTarget proves, before a command uses the folder at path, that it is the folder that target
// names. Every command that runs or writes in a folder checks it: a start, an action, a preview, a
// terminal, a test source pack, a merge, a push and the labels of files. An unset target is refused
// with ErrNoTarget. A worktree target passes. An attached target must be the top of a Git working
// tree at path whose history holds the target's first commit, as OpenAttached checks; a refusal is
// ErrFolderGone, ErrNotGitRepository, ErrOtherRepository or a folder that cannot be read.
func CheckTarget(ctx context.Context, path string, target *linkv1.FolderTarget) error {
	if err := targetShape(target); err != nil {
		return err
	}
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		return nil
	}
	reserved, _, err := openReserved(ctx, path, target.FirstCommit)
	if reserved != nil {
		_ = reserved.Dir.Close()
	}
	return err
}

// targetShape refuses an unset target with ErrNoTarget. A workspace target is a terminal's alone,
// which checks it itself, so it is refused here.
func targetShape(target *linkv1.FolderTarget) error {
	switch target.GetKind() {
	case linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE, linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED:
		return nil
	}
	return ErrNoTarget
}

// OnlyAttached returns target when it names an attached folder, and nil otherwise. A command that
// only ever uses the attached folder (a merge and its GitHub sync, a push, the labels of files and
// a test source pack) checks OnlyAttached(target), so that it refuses a worktree target as unset.
func OnlyAttached(target *linkv1.FolderTarget) *linkv1.FolderTarget {
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED {
		return target
	}
	return nil
}

// holdsFirstCommit says whether a checkout holds the first commit that the server stored. roots are
// the root commits of the history that the checkout's main branch reaches, unborn says that its
// checked-out branch has no commit, and expected is the stored first commit. A stored first commit
// must be one of the roots, so a history that gained another root still holds it. An absent first
// commit, which a folder without a commit had when it was attached, matches only an unborn
// checkout without roots.
func holdsFirstCommit(roots []string, expected *string, unborn bool) bool {
	if expected == nil {
		return unborn && len(roots) == 0
	}
	return !unborn && slices.Contains(roots, *expected)
}
