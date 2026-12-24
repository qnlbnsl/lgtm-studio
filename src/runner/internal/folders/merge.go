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
	"unicode"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

// MergeLimit is how long one merge may run before it is undone and refused.
const MergeLimit = 60 * time.Second

// mergesFolder is the folder of the runner's workspace that holds the temporary worktrees of
// merges. Each is the folder named after its operation inside it.
const mergesFolder = "merges"

// MaxConflictedPaths is the most conflicted paths that a refused merge reports.
const MaxConflictedPaths = 50

// maxConflictedPathBytes bounds one reported conflicted path.
const maxConflictedPathBytes = 4096

// mergeUndoLimit bounds the undoing of a merge and the removal of its temporary worktree, which
// run after the merge's own limit ended.
const mergeUndoLimit = 15 * time.Second

// ErrMergeUnknown says that a merge was cut off or failed, and that its undo could not be
// confirmed: the checkout may hold a lock, a change or a commit of the merge. No report is due, so
// the server refuses the merge with the reason "unknown", as after a restart.
var ErrMergeUnknown = errors.New("folders: the merge could not be confirmed undone")

// MergeOptions supplies the workspace, screening and the limit of a merge.
type MergeOptions struct {
	// Workspace is the runner's workspace. Temporary worktrees go into its folder merges.
	Workspace string
	// SafeKey reports whether a conflicted path holds no known secret.
	SafeKey func(string) bool
	// Limit bounds the merge. Zero means MergeLimit.
	Limit time.Duration
	// Git is the Git program. Empty means the one on the runner's search path.
	Git string
	// SigningKey is the machine's SSH signing key. A merge whose identity asks for signing signs
	// with it through the environment (2026-12-07). Empty leaves the checkout's own setting.
	SigningKey string
}

// MergeResult is a merge that was made or found made, or the fixed reason it was refused.
type MergeResult struct {
	Done               *linkv1.MergeDone
	Refusal            linkv1.MergeRefusal
	SigningNeedsUnlock bool
	// Conflicted holds the conflicted paths of a refusal with MERGE_REFUSAL_CONFLICT.
	Conflicted []string
	// ConflictedCut says that a conflicted path was left out.
	ConflictedCut bool
}

func mergeRefused(refusal linkv1.MergeRefusal) MergeResult { return MergeResult{Refusal: refusal} }

// MergeFolderRefusal returns the refusal of a merge whose main checkout the rule of identity refused
// with err: the folder is gone, is not a Git repository or holds another repository (issue 2033).
// Any other fault is FOLDER_CHANGED.
func MergeFolderRefusal(err error) linkv1.MergeRefusal {
	switch {
	case errors.Is(err, ErrFolderGone):
		return linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING
	case errors.Is(err, ErrNotGitRepository):
		return linkv1.MergeRefusal_MERGE_REFUSAL_NOT_A_GIT_REPOSITORY
	case errors.Is(err, ErrOtherRepository):
		return linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY
	default:
		return linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_CHANGED
	}
}

// MergeBranch merges the command's branch into its target in the repository of the main checkout.
//
// It opens the main checkout with the checks of a start. When the target is checked out there, it
// merges there, and refuses when the checkout holds a change. When the target is checked out in
// another worktree, it refuses. Otherwise it merges in a temporary worktree of the target in the
// folder merges/<operation> of the workspace, which it removes in every case without force.
//
// Git merges without fast-forward and without the repository's hooks, with the runner's own Git
// settings. A conflict is undone and its paths are listed. A merge that takes longer than the limit
// is undone and refused. Nothing is pushed.
//
// A nil error carries the result. The context's error means the merge was cut off; it is undone as
// far as possible, and no report is due. ErrMergeUnknown means that a merge that the limit cut
// off, or that failed, could not be confirmed undone.
func MergeBranch(ctx context.Context, command *linkv1.MergeBranch, opts MergeOptions) (MergeResult, error) {
	// The main checkout must be the attached folder (issues 1718 and 2033).
	main, _, err := OpenAttached(ctx, command.GetResolvedPath(), OnlyAttached(command.GetFolderTarget()))
	if main == nil {
		if !errors.Is(err, ErrNoTarget) && ctx.Err() != nil {
			return MergeResult{}, ctx.Err()
		}
		return mergeRefused(MergeFolderRefusal(err)), nil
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
		if !m.undo() {
			return MergeResult{}, ErrMergeUnknown
		}
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_TIMED_OUT), nil
	case err != nil:
		if !m.undo() {
			return MergeResult{}, ErrMergeUnknown
		}
		refused := mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED)
		refused.SigningNeedsUnlock = errors.Is(err, signing.ErrUnlock)
		return refused, nil
	}
	if m.temporary != "" {
		// A worktree that stays does not change the result: a merge is made, and a refused one was
		// undone.
		m.removeTemporary()
	}
	if result.Done.GetMergeCommit() != "" {
		IncludeMergePaths(mergeCtx, git, m.main, result.Done, opts.SafeKey)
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
	if m.command.GetExpectedHead() != "" || m.command.GetTestedBranch() != "" {
		if branch != "" || m.command.GetExpectedHead() == "" {
			return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), nil
		}
		branch = m.command.GetTestedBranch()
	}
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
	if tested := m.command.GetExpectedHead(); tested != "" && branchHead != tested {
		return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), nil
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
	if m.command.GetExpectedHead() != "" {
		// Only merge a tested tree. A divergent base needs an update and a new test.
		if _, code, err := m.git1(ctx, m.main, "merge-base", "--is-ancestor", targetHead, branchHead); err != nil || code != 0 {
			return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), err
		}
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
	identity := m.command.GetIdentity()
	if identity != nil {
		// The account that pushes for the project names the merge commit (stage 2, part 9).
		if !ValidIdentity(identity) {
			return mergeRefused(linkv1.MergeRefusal_MERGE_REFUSAL_FAILED), nil
		}
		args = append(args, IdentityArgs(identity)...)
	} else if _, code, err := m.git1(ctx, m.dir, "var", "GIT_COMMITTER_IDENT"); err != nil {
		return MergeResult{}, err
	} else if code != 0 {
		args = append(args, FallbackMergeIdentityArgs()...)
	}
	message := m.command.GetMessage()
	if m.command.GetRemoveCredits() {
		message = WithoutCredits(message, RepositoryPeople(func(args ...string) (string, int, error) {
			return m.git1(ctx, m.main, args...)
		}, targetHead, branchHead))
	}
	if strings.TrimSpace(message) == "" {
		message = fmt.Sprintf("Merge branch '%s' into %s", branch, target)
	}
	env := repositoryGitEnvironment(true)
	var wanted bool
	switch {
	case signing.Bot(identity):
		args = append(args, "-c", "commit.gpgSign=false")
	case identity.GetSign() && m.opts.SigningKey != "":
		// The merge commit is signed with the machine's key, through the environment, so the
		// checkout's own settings stay as they are (2026-12-07).
		env, wanted = gitenv.AppendConfig(env, signing.KeySettings(m.opts.SigningKey)...), true
	default:
		var err error
		wanted, err = signing.Wanted(ctx, m.git, m.dir, env)
		if err != nil {
			return MergeResult{}, err
		}
	}
	args = append(args, "merge", "--no-ff", "--no-verify", "--no-edit", "--no-stat", "--quiet", "-m", message, branchHead)
	m.started = true
	safety := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}
	_, err = signing.Run(ctx, m.git, m.dir, env, append(safety, args...)...)
	if errors.Is(err, signing.ErrUnlock) {
		if wanted {
			return MergeResult{}, err
		}
		return MergeResult{}, errFolderUnreadable
	}
	if ctx.Err() != nil {
		return MergeResult{}, err
	}
	if err != nil {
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

// IncludeMergePaths records the difference from the first parent for test index proposals.
// A missing or oversized difference cannot turn a completed merge into a failure.
func IncludeMergePaths(ctx context.Context, git, dir string, done *linkv1.MergeDone, safe func(string) bool) {
	if safe == nil {
		return
	}
	list, code, err := runRepositoryGit(ctx, git, dir, true, nil, "diff", "--no-ext-diff", "--no-renames",
		"--name-only", "-z", done.MergeCommit+"^1", done.MergeCommit, "--")
	if err != nil || code != 0 {
		return
	}
	done.ChangedPathsKnown = true
	size := 0
	for path := range strings.SplitSeq(strings.TrimSuffix(list, "\x00"), "\x00") {
		if path == "" {
			continue
		}
		if len(done.ChangedPaths) >= 512 || size+len(path) > 32<<10 || len(path) > 4096 || !utf8.ValidString(path) || !safe(path) {
			done.ChangedPathsKnown = false
			continue
		}
		size += len(path)
		done.ChangedPaths = append(done.ChangedPaths, path)
	}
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

// undo undoes a merge that its limit or the runner's stop cut off, or that failed, and removes the
// temporary worktree. It runs under its own short limit, and reports whether the merge is undone:
// the target holds its commit again, and nothing of the merge is left.
//
// A Git process that the limit killed leaves its index lock and the temporary files of its merge
// drivers. In a temporary worktree, which only the runner uses, the runner removes them and resets
// the target. In the main checkout, where an agent may run Git too, it only checks that the
// checkout holds no lock and no change, and that its HEAD is the target's commit.
func (m *merge) undo() bool {
	ctx, cancel := context.WithTimeout(context.Background(), mergeUndoLimit)
	defer cancel()
	undone := true
	if m.started && m.dir != "" {
		if m.dir == m.temporary {
			undone = m.resetTemporary(ctx)
		} else {
			undone = m.abort(ctx) && m.mainUndone(ctx)
		}
	}
	if m.temporary != "" {
		undone = m.removeTemporaryWithin(ctx) && undone
	}
	return undone
}

// mainUndone reports whether the main checkout holds no index lock and no change, and holds the
// target's commit at HEAD.
func (m *merge) mainUndone(ctx context.Context) bool {
	if gitPathExists(ctx, m.git, m.dir, "index.lock") {
		return false
	}
	status, code, err := m.git1(ctx, m.dir, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil || code != 0 || status != "" {
		return false
	}
	head, err := gitCommit(ctx, m.git, m.dir, "HEAD", true)
	return err == nil && head == m.targetHead
}

// resetTemporary undoes a merge in the runner's own temporary worktree: it removes the worktree's
// index lock, resets the target to its commit before the merge, and reports whether it holds it.
func (m *merge) resetTemporary(ctx context.Context) bool {
	if !removeGitLock(ctx, m.git, m.dir) {
		return false
	}
	if _, code, err := m.git1(ctx, m.dir, "reset", "--hard", "--quiet", m.targetHead); err != nil || code != 0 {
		return false
	}
	head, err := gitCommit(ctx, m.git, m.dir, "HEAD", true)
	return err == nil && head == m.targetHead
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
	return removeMergeWorktree(ctx, m.git, m.temporary)
}

// removeMergeWorktree removes a temporary worktree of a merge without force, and reports whether it
// is gone. It first removes the untracked and ignored files that a merge driver left, which would
// stop the removal.
func removeMergeWorktree(ctx context.Context, git, path string) bool {
	if _, code, err := runRepositoryGit(ctx, git, path, true, nil, "clean", "-ffdxq"); err != nil || code != 0 {
		return false
	}
	if _, code, err := runRepositoryGit(ctx, git, path, true, nil, "worktree", "remove", path); err != nil || code != 0 {
		return false
	}
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// gitPathExists reports whether the file that Git names by name in the Git folder of the checkout
// dir exists. A failure to ask counts as present.
func gitPathExists(ctx context.Context, git, dir, name string) bool {
	path, code, err := runRepositoryGit(ctx, git, dir, true, nil, "rev-parse", "--path-format=absolute", "--git-path", name)
	if err != nil || code != 0 {
		return true
	}
	_, err = os.Lstat(strings.TrimSuffix(path, "\n"))
	return !errors.Is(err, fs.ErrNotExist)
}

// removeGitLock removes the index lock of a worktree that only the runner uses, and reports whether
// none is left.
func removeGitLock(ctx context.Context, git, dir string) bool {
	path, code, err := runRepositoryGit(ctx, git, dir, true, nil, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
	if err != nil || code != 0 {
		return false
	}
	err = os.Remove(strings.TrimSuffix(path, "\n"))
	return err == nil || errors.Is(err, fs.ErrNotExist)
}

// RemoveCutMerges removes the temporary worktree of every merge that a stop of the runner cut off,
// at the runner's start: the folders of the folder merges of the workspace. It aborts an unfinished
// merge there and removes the worktree without force. A merge commit that Git made before the stop
// stays on the target: the server refused the merge as unknown, and the repository agent checks
// the target. It returns the first error.
func RemoveCutMerges(ctx context.Context, workspace string) error {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return nil
	}
	parent := filepath.Join(workspace, mergesFolder)
	entries, err := os.ReadDir(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	git := FindGit()
	if git == "" {
		return errFolderUnreadable
	}
	var first error
	for _, entry := range entries {
		// Only a folder named after an operation is a temporary worktree of a merge.
		if !entry.IsDir() || !validCloneNoteName(entry.Name()) {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		if info, err := os.Lstat(filepath.Join(path, ".git")); err != nil || !info.Mode().IsRegular() {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, mergeUndoLimit)
		// The folder must be the top of its own worktree, so that nothing outside it is reset.
		top, code, err := runRepositoryGit(ctx, git, path, true, nil, "rev-parse", "--show-toplevel")
		removed := err == nil && code == 0 && samePath(strings.TrimSuffix(top, "\n"), path) && removeGitLock(ctx, git, path)
		if removed {
			if _, code, err := runRepositoryGit(ctx, git, path, true, nil, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err == nil && code == 0 {
				_, code, err = runRepositoryGit(ctx, git, path, true, nil, "merge", "--abort")
				removed = err == nil && code == 0
			}
		}
		if removed {
			_, code, err := runRepositoryGit(ctx, git, path, true, nil, "reset", "--hard", "--quiet")
			removed = err == nil && code == 0 && removeMergeWorktree(ctx, git, path)
		}
		cancel()
		if !removed {
			first = cmpFirst(first, errFolderUnreadable)
		}
	}
	return first
}

// ValidIdentity accepts the identity of a commit: a name of 1 to 256 bytes and an address of 3 to
// 254 bytes, both valid UTF-8 without a control character, an angle bracket or a space at an end.
// The address holds no space and one @.
func ValidIdentity(identity *linkv1.GitIdentity) bool {
	name, email := identity.GetName(), identity.GetEmail()
	if len(name) < 1 || len(name) > 256 || len(email) < 3 || len(email) > 254 ||
		strings.Count(email, "@") != 1 || strings.ContainsRune(email, ' ') {
		return false
	}
	for _, text := range []string{name, email} {
		if !utf8.ValidString(text) || strings.TrimSpace(text) != text || strings.ContainsAny(text, "<>") {
			return false
		}
		for _, r := range text {
			if r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
				return false
			}
		}
	}
	return true
}

// IdentityArgs returns the settings of Git that make the identity the author and the committer of
// a commit. They replace user.*, author.* and committer.* of every settings file; the runner runs
// Git without its variables GIT_AUTHOR_* and GIT_COMMITTER_*.
func IdentityArgs(identity *linkv1.GitIdentity) []string {
	name, email := identity.GetName(), identity.GetEmail()
	return []string{
		"-c", "user.name=" + name, "-c", "user.email=" + email,
		"-c", "author.name=" + name, "-c", "author.email=" + email,
		"-c", "committer.name=" + name, "-c", "committer.email=" + email,
	}
}

// FallbackMergeIdentityArgs names a merge commit when Git has no committer identity.
func FallbackMergeIdentityArgs() []string {
	return IdentityArgs(&linkv1.GitIdentity{Name: "LGTM Studio", Email: "lgtm-studio@localhost"})
}

// generatedCredit is the start of the line of a harness that says it wrote a change.
const generatedCredit = "generated with"

// WithoutCredits returns the message without the agent credits (stage 2, part 9): each line that
// starts with Co-Authored-By: and whose address names no person of the repository, and each line
// that starts with "Generated with", also after the symbols that Claude Code puts before it. Both
// starts are compared without case, as Git compares the keys of trailers. person is asked only
// when a Co-Authored-By: line is present; nil names no one. Blank lines left at the end go.
func WithoutCredits(message string, person func(email string) bool) string {
	lines := strings.Split(message, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if creditLine(line, person) {
			continue
		}
		kept = append(kept, line)
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	if len(kept) == 0 {
		return ""
	}
	text := strings.Join(kept, "\n")
	if strings.HasSuffix(message, "\n") {
		text += "\n"
	}
	return text
}

func creditLine(line string, person func(string) bool) bool {
	trimmed := strings.TrimSpace(line)
	const coAuthor = "co-authored-by:"
	if len(trimmed) >= len(coAuthor) && strings.EqualFold(trimmed[:len(coAuthor)], coAuthor) {
		email := trimmed[len(coAuthor):]
		if open, close := strings.LastIndexByte(email, '<'), strings.LastIndexByte(email, '>'); open >= 0 && close > open {
			email = email[open+1 : close]
		}
		email = strings.TrimSpace(email)
		return email == "" || person == nil || !person(email)
	}
	// The symbols before the words, such as the robot face of Claude Code, are not letters.
	words := strings.TrimLeftFunc(trimmed, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return len(words) >= len(generatedCredit) && strings.EqualFold(words[:len(generatedCredit)], generatedCredit)
}

// RepositoryPeople returns a check of whether an address is the author's or the committer's of a
// commit of the named heads. Git looks for each address once, without case, as a fixed string
// between angle brackets. git runs Git in the repository. A history that cannot be read names no
// one.
func RepositoryPeople(git func(args ...string) (string, int, error), heads ...string) func(string) bool {
	known := map[string]bool{}
	return func(email string) bool {
		email = strings.ToLower(email)
		if found, ok := known[email]; ok {
			return found
		}
		found := false
		for _, header := range []string{"--author=", "--committer="} {
			args := append([]string{"log", "--no-mailmap", "-F", "-i", "-n", "1", "--format=%H", header + "<" + email + ">", "--end-of-options"}, heads...)
			if out, code, err := git(args...); err == nil && code == 0 && strings.TrimSpace(out) != "" {
				found = true
				break
			}
		}
		known[email] = found
		return found
	}
}
