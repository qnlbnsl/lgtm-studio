package folders

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// MergeLimit is how long one merge may run before it is undone and refused.
const MergeLimit = 60 * time.Second

// mergesFolder is the folder of the client's workspace that holds the temporary worktrees of
// merges. Each is the folder named after its operation inside it.
const mergesFolder = "merges"

// MaxConflictedPaths is the most conflicted paths that a refused merge reports.
const MaxConflictedPaths = 50

// maxConflictedPathBytes bounds one reported conflicted path.
const maxConflictedPathBytes = 4096

// mergeUndoLimit bounds the undoing of a merge and the removal of its temporary worktree, which
// run after the merge's own limit ended.
const mergeUndoLimit = 15 * time.Second

// fallbackMergeIdentity names the merge commit when the client's own Git settings name no one.
var fallbackMergeIdentity = []string{"-c", "user.name=LGTM Studio", "-c", "user.email=lgtm-studio@localhost"}

// MergeOptions supplies the workspace, screening and the limit of a merge.
type MergeOptions struct {
	// Workspace is the client's workspace. Temporary worktrees go into its folder merges.
	Workspace string
	// SafeKey reports whether a conflicted path holds no known secret.
	SafeKey func(string) bool
	// Limit bounds the merge. Zero means MergeLimit.
	Limit time.Duration
	// Git is the Git program. Empty means the one on the client's search path.
	Git string
}

// MergeResult is a merge that was made or found made, or the fixed reason it was refused.
type MergeResult struct {
	Done    *linkv1.MergeDone
	Refusal linkv1.MergeRefusal
	// Conflicted holds the conflicted paths of a refusal with MERGE_REFUSAL_CONFLICT.
	Conflicted []string
	// ConflictedCut says that a conflicted path was left out.
	ConflictedCut bool
}

func mergeRefused(refusal linkv1.MergeRefusal) MergeResult { return MergeResult{Refusal: refusal} }

// MergeBranch merges the command's branch into its target in the repository of the main checkout.
//
// It opens the main checkout with the checks of a start. When the target is checked out there, it
// merges there, and refuses when the checkout holds a change. When the target is checked out in
// another worktree, it refuses. Otherwise it merges in a temporary worktree of the target in the
// folder merges/<operation> of the workspace, which it removes in every case without force.
//
// Git merges without fast-forward and without the repository's hooks, with the client's own Git
// settings. A conflict is undone and its paths are listed. A merge that takes longer than the limit
// is undone and refused. Nothing is pushed.
//
// A nil error carries the result. The context's error means the merge was cut off; it is undone as
// far as possible, and no report is due.
func MergeBranch(ctx context.Context, command *linkv1.MergeBranch, opts MergeOptions) (MergeResult, error) {
	main, reason := OpenReserved(ctx, command.GetResolvedPath(), command.FirstCommit)
	if main == nil {
		if ctx.Err() != nil {
			return MergeResult{}, ctx.Err()
		}
		if reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING {
			return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING), nil
		}
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_CHANGED), nil
	}
	defer main.Dir.Close()

	git := opts.Git
	if git == "" {
		git = FindGit()
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = MergeLimit
	}
	mergeCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	m := &merge{git: git, main: main.Path, command: command, opts: opts}
	result, err := m.run(mergeCtx)
	switch {
	case ctx.Err() != nil:
		m.undo()
		return MergeResult{}, ctx.Err()
	case mergeCtx.Err() != nil:
		m.undo()
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_TIMED_OUT), nil
	case err != nil:
		m.undo()
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), nil
	}
	if m.temporary != "" {
		// A worktree that stays does not change the result: a merge is made, and a refused one was
		// undone.
		m.removeTemporary()
	}
	return result, nil
}

// merge is the state of one merge, kept so that it can be undone.
type merge struct {
	git     string
	main    string
	command *linkv1.MergeBranch
	opts    MergeOptions

	// dir is the checkout where Git merges, and targetHead the target's commit before the merge.
	dir        string
	targetHead string
	// temporary is the temporary worktree of the target, when the merge made one.
	temporary string
	// started says that Git's merge ran in dir.
	started bool
}

func (m *merge) git1(ctx context.Context, dir string, args ...string) (string, int, error) {
	return runRepositoryGit(ctx, m.git, dir, true, nil, args...)
}

func (m *merge) run(ctx context.Context) (MergeResult, error) {
	target, branch := m.command.GetTarget(), m.command.GetBranch()
	if m.git == "" {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), nil
	}
	if !validGitBranch(ctx, m.git, target) {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_MISSING), ctx.Err()
	}
	if !validGitBranch(ctx, m.git, branch) {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_BRANCH_MISSING), ctx.Err()
	}
	targetHead, err := gitCommit(ctx, m.git, m.main, "refs/heads/"+target, true)
	if err != nil {
		return MergeResult{}, err
	}
	if targetHead == "" {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_MISSING), nil
	}
	branchHead, err := gitCommit(ctx, m.git, m.main, "refs/heads/"+branch, true)
	if err != nil {
		return MergeResult{}, err
	}
	if branchHead == "" {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_BRANCH_MISSING), nil
	}
	m.targetHead = targetHead

	// A branch whose head is already in the target needs no merge.
	switch _, code, err := m.git1(ctx, m.main, "merge-base", "--is-ancestor", branchHead, targetHead); {
	case err != nil:
		return MergeResult{}, err
	case code == 0:
		return MergeResult{Done: &linkv1.MergeDone{BranchHead: branchHead, AlreadyMerged: true}}, nil
	case code != 1:
		return MergeResult{}, errFolderUnreadable
	}

	holder, err := m.targetHolder(ctx, target)
	if err != nil {
		return MergeResult{}, err
	}
	switch holder {
	case "":
		if err := m.addTemporary(ctx, target); err != nil {
			return MergeResult{}, err
		}
		m.dir = m.temporary
	case m.main:
		m.dir = m.main
		status, code, err := m.git1(ctx, m.main, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
		if err != nil {
			return MergeResult{}, err
		}
		if code != 0 {
			return MergeResult{}, errFolderUnreadable
		}
		if status != "" {
			return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_NOT_CLEAN), nil
		}
	default:
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_BUSY), nil
	}

	args := []string{}
	if _, code, err := m.git1(ctx, m.dir, "var", "GIT_COMMITTER_IDENT"); err != nil {
		return MergeResult{}, err
	} else if code != 0 {
		args = append(args, fallbackMergeIdentity...)
	}
	message := m.command.GetMessage()
	if strings.TrimSpace(message) == "" {
		message = fmt.Sprintf("Merge branch '%s' into %s", branch, target)
	}
	args = append(args, "merge", "--no-ff", "--no-verify", "--no-edit", "--no-stat", "--quiet", "-m", message, branchHead)
	m.started = true
	_, code, err := m.git1(ctx, m.dir, args...)
	if err != nil {
		return MergeResult{}, err
	}
	if code != 0 {
		return m.refuseMerge(ctx)
	}
	merged, err := gitCommit(ctx, m.git, m.dir, "HEAD", true)
	if err != nil {
		return MergeResult{}, err
	}
	now, err := gitCommit(ctx, m.git, m.main, "refs/heads/"+target, true)
	if err != nil {
		return MergeResult{}, err
	}
	if merged == "" || merged == targetHead || now != merged {
		return MergeResult{}, errFolderUnreadable
	}
	return MergeResult{Done: &linkv1.MergeDone{MergeCommit: merged, BranchHead: branchHead}}, nil
}

// refuseMerge lists the conflicted paths of a merge that Git did not finish, and undoes it.
func (m *merge) refuseMerge(ctx context.Context) (MergeResult, error) {
	listed, code, err := m.git1(ctx, m.dir, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return MergeResult{}, err
	}
	if !m.abort(ctx) {
		return MergeResult{}, errFolderUnreadable
	}
	if code != 0 || listed == "" {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), nil
	}
	result := mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT)
	for path := range strings.SplitSeq(strings.TrimSuffix(listed, "\x00"), "\x00") {
		switch {
		case path == "":
		case len(result.Conflicted) == MaxConflictedPaths, len(path) > maxConflictedPathBytes,
			!utf8.ValidString(path), m.opts.SafeKey == nil || !m.opts.SafeKey(path):
			result.ConflictedCut = true
		default:
			result.Conflicted = append(result.Conflicted, path)
		}
	}
	return result, nil
}

// abort undoes a merge that Git left unfinished, and reports whether the checkout holds the
// target's commit again.
func (m *merge) abort(ctx context.Context) bool {
	if _, code, err := m.git1(ctx, m.dir, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil && code == 0 {
		if _, code, err := m.git1(ctx, m.dir, "merge", "--abort"); err != nil || code != 0 {
			return false
		}
	}
	head, err := gitCommit(ctx, m.git, m.dir, "HEAD", true)
	if err != nil {
		return false
	}
	if head != m.targetHead {
		// Git finished the merge commit before it was stopped. Move the target back, keeping any
		// change of the checkout that does not touch the merge.
		if _, code, err := m.git1(ctx, m.dir, "reset", "--keep", "--quiet", m.targetHead); err != nil || code != 0 {
			return false
		}
	}
	return true
}

// undo undoes a merge that its limit or the client's stop cut off, and removes the temporary
// worktree. It runs under its own short limit.
func (m *merge) undo() {
	ctx, cancel := context.WithTimeout(context.Background(), mergeUndoLimit)
	defer cancel()
	if m.started && m.dir != "" {
		m.abort(ctx)
	}
	if m.temporary != "" {
		m.removeTemporaryWithin(ctx)
	}
}

// targetHolder returns the worktree that has the target checked out, or an empty string. The main
// checkout is returned as m.main.
func (m *merge) targetHolder(ctx context.Context, target string) (string, error) {
	listed, code, err := m.git1(ctx, m.main, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", errFolderUnreadable
	}
	var current string
	first := true
	var mainPath string
	for field := range strings.SplitSeq(listed, "\x00") {
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			current = path
			if first {
				mainPath, first = path, false
			}
			continue
		}
		if ref, ok := strings.CutPrefix(field, "branch "); ok && ref == "refs/heads/"+target {
			if current == mainPath && samePath(current, m.main) {
				return m.main, nil
			}
			return current, nil
		}
	}
	return "", nil
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// addTemporary makes the temporary worktree of the target.
func (m *merge) addTemporary(ctx context.Context, target string) error {
	operation := m.command.GetOperationId()
	if !validCloneNoteName(operation) || !filepath.IsAbs(m.opts.Workspace) || filepath.Clean(m.opts.Workspace) != m.opts.Workspace {
		return errFolderUnusable
	}
	parent := filepath.Join(m.opts.Workspace, mergesFolder)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	path := filepath.Join(parent, operation)
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return errFolderUnusable
	}
	_, code, err := m.git1(ctx, m.main, "worktree", "add", "--quiet", path, target)
	if err != nil {
		if _, statErr := os.Lstat(path); statErr == nil {
			m.temporary = path
		}
		return err
	}
	if code != 0 {
		return errFolderUnreadable
	}
	m.temporary = path
	return nil
}

func (m *merge) removeTemporary() bool {
	ctx, cancel := context.WithTimeout(context.Background(), mergeUndoLimit)
	defer cancel()
	return m.removeTemporaryWithin(ctx)
}

// removeTemporaryWithin removes the temporary worktree without force, and reports whether it is gone.
func (m *merge) removeTemporaryWithin(ctx context.Context) bool {
	if _, code, err := m.git1(ctx, m.main, "worktree", "remove", m.temporary); err != nil || code != 0 {
		return false
	}
	_, err := os.Lstat(m.temporary)
	return errors.Is(err, fs.ErrNotExist)
}
