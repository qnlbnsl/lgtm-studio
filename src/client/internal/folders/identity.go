package folders

import (
	"context"
	"errors"
	"slices"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The rule of identity (issue 2033, the orchestrator's decision of 2026-12-06 in its review round
// 1). An attached folder is identified by its resolved path and the set of root commits of its
// history. The client writes nothing into a folder to recognize it, and it does not compare the
// remote. The same rule holds on the server, in foldertarget.SharesRoot.
//
//  1. The folder at the saved path exists and is a Git repository; otherwise the refusal says which
//     of the two it is not.
//  2. The saved set and the folder's set are compared only when both are known and not empty. They
//     must share at least one root; otherwise the folder holds another repository.
//  3. A saved set that is empty or unknown accepts a folder with roots, and the server records the
//     folder's set from the next report that carries it: a look, an Add, a creation, a clone or the
//     start of an agent.
//  4. A shallow folder's roots are unknown, not empty: it is accepted, and its roots are recorded
//     after it was deepened.
//
// A fresh clone of the same repository at the same path is therefore the same folder.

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
	// ErrOtherRepository refuses an attached folder whose roots share none with the roots that the
	// server stored for it.
	ErrOtherRepository = errors.New(OtherRepositorySentence)
	// ErrNoTarget refuses a command that names no folder target or an invalid one.
	ErrNoTarget = errors.New(noTargetSentence)
)

// CheckTarget proves, before a command uses the folder at path, that it is the folder that target
// names. Every command that runs or writes in a folder checks it: a start, an action, a preview, a
// terminal, a test source pack, a merge, a push and the labels of files. An unset target is refused
// with ErrNoTarget. A worktree target passes. An attached target must be the top of a Git working
// tree at path that the rule of identity accepts for the target's root commits, as OpenAttached
// checks; a refusal is ErrFolderGone, ErrNotGitRepository, ErrOtherRepository or a folder that
// cannot be read.
func CheckTarget(ctx context.Context, path string, target *linkv1.FolderTarget) error {
	if err := targetShape(target); err != nil {
		return err
	}
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		return nil
	}
	reserved, _, err := openReserved(ctx, path, target.GetRootCommits())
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

// sharesRoot is rule 2: the saved roots and the folder's roots are compared only when both are
// known and not empty, and then they must share at least one root. An unknown set is empty here.
func sharesRoot(saved, folder []string) bool {
	if len(saved) == 0 || len(folder) == 0 {
		return true
	}
	for _, root := range folder {
		if slices.Contains(saved, root) {
			return true
		}
	}
	return false
}

// savedRoots returns the saved set of a command that names its folder only by a first commit,
// such as a branch log or the lead's checkout of a worktree start.
func savedRoots(firstCommit *string) []string {
	if firstCommit == nil || *firstCommit == "" {
		return nil
	}
	return []string{*firstCommit}
}
