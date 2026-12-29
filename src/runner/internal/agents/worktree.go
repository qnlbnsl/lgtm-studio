package agents

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
)

// worktreesFolder is the folder of the runner's workspace that holds the worktrees of workers.
// Each worktree is the folder named after its agent inside it.
const worktreesFolder = "worktrees"

const maxWorktreeBranchBytes = 255

var errWorktreeRefused = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED)

// worktreeGit finds the Git program for worktrees. Tests replace it.
var worktreeGit = findWorktreeGit

// openWorktree prepares the checkout of a start with StartAgent.worktree_branch.
//
// It opens the lead's checkout that resolved_path and folder_target name, with the checks of
// sprint 5, and reads it without claiming it. It then makes the worktree of the branch in the
// folder named after the agent under the workspace, closes the lead's checkout, and opens the
// worktree with the same checks. The caller claims the returned checkout as the start's own, and
// AgentStarted reports its Path as worktree_path.
//
// The reason is FOLDER_MISSING or FOLDER_CHANGED when the lead's checkout fails its checks,
// WORKTREE_REFUSED when the worktree cannot be made, and START_TIMED_OUT when ctx ended.
func openWorktree(ctx context.Context, workspace, agentID string, request *linkv1.StartAgent) (*folders.Reserved, linkv1.AgentReportReason) {
	checkout, reason, _ := openAttachedWorktree(ctx, workspace, agentID, request)
	return checkout, reason
}

// errNotRunnerWorktree refuses a worktree target as the source of a new worktree when the folder
// is not a worktree in the runner's own folder of worktrees (issue 1718).
var errNotRunnerWorktree = errors.New("The folder at this path is not a worktree that this machine made.")

// openAttachedWorktree is openWorktree, and it also returns the error of a refused target. The
// source of the worktree is the folder that StartAgent.folder_target names, and the worktree is
// made only after its check (issues 1718 and 2033). The source and the new worktree must both
// share a root with the target's whole set. A worktree source, the lead's own worktree, must also
// be a worktree in the runner's folder of worktrees. The returned checkout carries the roots
// observed in the source, which the start reports.
func openAttachedWorktree(ctx context.Context, workspace, agentID string, request *linkv1.StartAgent) (*folders.Reserved, linkv1.AgentReportReason, error) {
	target := request.GetFolderTarget()
	source, err := projectPath(ctx, workspace, request.GetResolvedPath(), true)
	if err != nil {
		if ctx.Err() != nil {
			return nil, startupReason(ctx.Err()), nil
		}
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, err
	}
	lead, reason, err := openProjectSource(ctx, source, target, request.WorktreeStartPoint != nil && !request.ImportLead)
	if lead != nil && target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE && !runnerWorktree(workspace, lead.Path) {
		_ = lead.Dir.Close()
		lead, reason, err = nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED, errNotRunnerWorktree
	}
	if lead == nil {
		return nil, reason, err
	}
	roots := slices.Clone(lead.Roots)
	direct := request.ImportLead && importdestination.IsLocalBranch(request.GetWorktreeBranch()) && fullCommitName(request.GetWorktreeStartPoint()) && !request.KeepCheckout
	path, err := preparePinnedWorktree(ctx, workspace, agentID, request.GetWorktreeBranch(), request.WorktreeStartPoint, lead, false, direct, request.GetRecoverImportBranch())
	_ = lead.Dir.Close()
	if err != nil {
		return nil, startupReason(err), nil
	}
	checkout, reason, _ := folders.OpenAttached(ctx, path, target)
	if checkout == nil {
		if ctx.Err() != nil {
			return nil, startupReason(ctx.Err()), nil
		}
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, nil
	}
	checkout.Roots = roots
	return checkout, reason, nil
}

type importRefreshOutcome uint8

const (
	importRefreshRefused importRefreshOutcome = iota
	importRefreshReady
	importRefreshConflict
)

func importRefreshGoal(goal, revision string) string {
	return "The import worktree has a conflict or an unfinished merge commit. Complete that merge first. Then merge the latest refresh revision " + revision + " into the import branch if it is not already included. Preserve outside changes and approved import assets. If a decision is needed, describe the conflict without asking the owner for Git work.\n\n" + goal
}

// After claiming either a retained or a recreated import checkout, advance
// only its own branch. A retry may already contain the revision and new work.
func refreshImportWorktree(ctx context.Context, workspace, agent string, tree *folders.Reserved, request *linkv1.StartAgent, stateDir string) importRefreshOutcome {
	revision := request.ImportRefreshCommit
	branch := request.GetWorktreeBranch()
	if request.CheckoutRecovery != nil {
		branch = request.CheckoutRecovery.Branch
	}
	if !request.ImportLead || request.TeamLead || !fullCommitName(revision) || !importdestination.IsLocalBranch(branch) ||
		tree == nil || tree.Branch == nil || *tree.Branch != branch || tree.Path != ownWorktreePath(workspace, agent) || !acpDirectoryMatches(tree.Dir) {
		return importRefreshRefused
	}
	git := worktreeGit()
	run := func(args ...string) (string, error) { return worktreeGitOutput(ctx, git, tree.Path, args...) }
	// An unfinished merge can predate the watched revision. Let the lead
	// finish it even if the branch already includes the requested commit.
	pending := func() bool {
		_, err := run("rev-parse", "--verify", "MERGE_HEAD")
		return err == nil
	}
	if pending() {
		return importRefreshConflict
	}
	if _, err := run("merge-base", "--is-ancestor", revision, "HEAD"); err == nil {
		return importRefreshReady
	}
	args := folders.FallbackMergeIdentityArgs()
	if identity := request.GitIdentity; identity != nil {
		if !folders.ValidIdentity(identity) {
			return importRefreshRefused
		}
		args = folders.IdentityArgs(identity)
		if signing.Bot(identity) {
			args = append(args, "-c", "commit.gpgSign=false")
		} else if identity.Sign {
			if key := signing.ReadyKey(stateDir); key != "" {
				for _, setting := range signing.KeySettings(key) {
					args = append(args, "-c", setting.Key+"="+setting.Value)
				}
			}
		}
	}
	// Git can preserve unrelated edits and untracked files. Let it reject
	// overlaps without stashing work or overwriting ignored files.
	args = append(args, "merge", "--ff", "--no-edit", "--no-autostash", "--no-overwrite-ignore", "-m", "Refresh the import from its base", revision)
	if _, err := run(args...); err != nil {
		if pending() {
			return importRefreshConflict
		}
		return importRefreshRefused
	}
	if _, err := run("merge-base", "--is-ancestor", revision, "HEAD"); err != nil {
		return importRefreshRefused
	}
	return importRefreshReady
}

// runnerWorktree says whether the resolved path is a worktree in the runner's folder of worktrees
// under workspace: a folder directly inside it.
func runnerWorktree(workspace, path string) bool {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return false
	}
	parent, err := filepath.EvalSymlinks(filepath.Join(workspace, worktreesFolder))
	if err != nil {
		return false
	}
	return filepath.Dir(path) == parent && validWorktreeFolderName(filepath.Base(path))
}

// makeWorktree makes the worktree of branch for agentID from the commit that the lead's checkout
// holds, as makeWorktreeFrom does without a start point.
func makeWorktree(ctx context.Context, workspace, agentID, branch string, lead *folders.Reserved) (string, error) {
	return makeWorktreeFrom(ctx, workspace, agentID, branch, nil, lead)
}

// makeWorktreeFrom makes the worktree of branch for agentID and returns its resolved path.
//
// When the branch exists and no other worktree holds it, the worktree checks it out, and
// startPoint is ignored. When it does not exist, the worktree creates it from the commit that
// startPoint names, or, without a start point, from the commit that the lead's checkout holds
// now. From stage 1 a project's lead starts its branch from the head of its merge target this
// way. A start point is a local branch of the checkout, or a full commit name; anything else, and
// a start point that names nothing in the checkout, is refused. Git itself refuses a branch that
// another worktree, or the lead's checkout, holds. An unborn lead is refused. A folder of the
// agent that already holds a worktree of the same repository on the same branch, left by an
// earlier start of the agent, is used again. Any other folder at that place is refused.
func makeWorktreeFrom(ctx context.Context, workspace, agentID, branch string, startPoint *string, lead *folders.Reserved) (string, error) {
	return prepareWorktree(ctx, workspace, agentID, branch, startPoint, lead, false)
}

// Only a new branch and folder may receive edits from a repository chat.
func prepareWorktree(ctx context.Context, workspace, agentID, branch string, startPoint *string, lead *folders.Reserved, fresh bool) (string, error) {
	return preparePinnedWorktree(ctx, workspace, agentID, branch, startPoint, lead, fresh, false, false)
}

// A merge commit on GitHub can leave the local import branch behind
// the base. Only advance a single generated file still present in that base.
func mergedImportSetup(ctx context.Context, git, dir, tip, base string) bool {
	return checkout.MergedImportTip(tip, base, func(args ...string) (string, error) {
		return worktreeGitOutputLimit(ctx, git, dir, 512<<10, append([]string{"--no-replace-objects"}, args...)...)
	})
}

func preparePinnedWorktree(ctx context.Context, workspace, agentID, branch string, startPoint *string, lead *folders.Reserved, fresh, pinned, recoverImport bool) (string, error) {
	git := worktreeGit()
	if git == "" || lead == nil || lead.Unborn || !validWorktreeFolderName(agentID) ||
		!filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || !validWorktreeBranch(ctx, git, branch) {
		return "", worktreeFailure(ctx)
	}
	parent := filepath.Join(workspace, worktreesFolder)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", worktreeFailure(ctx)
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	target := filepath.Join(parent, agentID)
	if folderWithinWorktree(lead.Path, target) {
		return "", worktreeFailure(ctx)
	}

	commonDir, err := worktreeGitPath(ctx, git, lead.Path, "--git-common-dir")
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	unlock, err := folders.LockWorktreeRepository(ctx, commonDir)
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	defer unlock()
	// Recovery requires the retained branch to contain the original selection.
	// Never recreate a missing branch or fast-forward it during recovery.
	expected := startPoint
	if recoverImport {
		if !pinned || startPoint == nil || !fullCommitName(*startPoint) {
			return "", worktreeFailure(ctx)
		}
		tip, err := worktreeGitOutput(ctx, git, lead.Path, "show-ref", "--verify", "--hash", "refs/heads/"+branch)
		if err != nil {
			return "", worktreeFailure(ctx)
		}
		if _, err := worktreeGitOutput(ctx, git, lead.Path, "--no-replace-objects", "merge-base", "--is-ancestor", *startPoint, tip); err != nil {
			return "", worktreeFailure(ctx)
		}
		expected = &tip
	}
	matchingTip := func() bool {
		if !pinned {
			return true
		}
		if expected == nil || !fullCommitName(*expected) {
			return false
		}
		tip, err := worktreeGitOutput(ctx, git, target, "rev-parse", "--verify", "HEAD")
		return err == nil && tip == *expected
	}
	if _, err := os.Lstat(target); err == nil {
		if !fresh && reusableWorktree(ctx, git, target, branch, commonDir) && matchingTip() && protectWorktree(ctx, git, target) == nil {
			return target, nil
		}
		return "", worktreeFailure(ctx)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", worktreeFailure(ctx)
	}

	// The error of each Git command below lands in err, so a failed command refuses the start. A
	// show-ref error other than "no result" refuses it as well.
	ref := "refs/heads/" + branch
	var basicTip string
	if pinned && !recoverImport {
		if startPoint == nil || !fullCommitName(*startPoint) {
			return "", worktreeFailure(ctx)
		}
		// Never take over an unrelated branch, even if it is an ancestor.
		if tip, e := worktreeGitOutput(ctx, git, lead.Path, "show-ref", "--verify", "--hash", ref); e == nil && tip != *startPoint {
			if !mergedImportSetup(ctx, git, lead.Path, tip, *startPoint) {
				return "", worktreeFailure(ctx)
			}
			basicTip = tip
		}
	}
	var base string
	_, err = worktreeGitOutput(ctx, git, lead.Path, "show-ref", "--verify", "--quiet", ref)
	switch {
	case err == nil:
		if fresh {
			return "", worktreeFailure(ctx)
		}
		_, err = worktreeGitOutput(ctx, git, lead.Path, "worktree", "add", "--quiet", "--lock", "--reason", worktreeLockReason, target, branch)
		if err == nil && basicTip != "" {
			current, e := worktreeGitOutput(ctx, git, target, "rev-parse", "HEAD")
			if e != nil || current != basicTip {
				return "", worktreeFailure(ctx)
			}
			if _, e := worktreeGitOutput(ctx, git, target, "--no-replace-objects", "merge-base", "--is-ancestor", basicTip, *startPoint); e == nil {
				_, err = worktreeGitOutput(ctx, git, target, "merge", "--ff-only", "--no-autostash", "--no-overwrite-ignore", *startPoint)
			} else if _, err = worktreeGitOutput(ctx, git, target, "update-ref", "refs/lgtm/delivered/"+basicTip, basicTip); err == nil {
				// The base has this import as one commit. The reference keeps the import's own commits.
				_, err = worktreeGitOutput(ctx, git, target, "reset", "--quiet", "--keep", *startPoint)
			}
		}
		if err == nil {
			base = worktreeBranchBase(ctx, git, lead.Path, branch, startPoint)
		}
	case errors.Is(err, errWorktreeNoResult) && !recoverImport:
		var commit string
		commit, err = worktreeStartCommit(ctx, git, lead.Path, startPoint)
		if err == nil {
			_, err = worktreeGitOutput(ctx, git, lead.Path, "worktree", "add", "--quiet", "--lock", "--reason", worktreeLockReason, "-b", branch, target, commit)
			base = commit
		}
	}
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	if !reusableWorktree(ctx, git, target, branch, commonDir) || !matchingTip() {
		return "", worktreeFailure(ctx)
	}
	// The start commit is the base of the changed paths of a test run of this worktree, and of a
	// worker in it (rule 54 of the testing runner). Without it every suite runs in full, so a
	// failure to record it does not refuse the start.
	if base != "" {
		_ = testsource.RecordBase(ctx, target, base, testsource.Options{Git: git})
	}
	return target, nil
}

// worktreeBranchBase returns the base of a worktree of a branch that existed before: the commit
// where the branch left its start point, or the commit that the lead's checkout holds. It is
// empty when Git cannot tell.
func worktreeBranchBase(ctx context.Context, git, dir, branch string, startPoint *string) string {
	start, err := worktreeStartCommit(ctx, git, dir, startPoint)
	if err != nil {
		return ""
	}
	base, err := worktreeGitOutput(ctx, git, dir, "merge-base", "--end-of-options", start, "refs/heads/"+branch)
	if err != nil || !fullCommitName(base) {
		return ""
	}
	return base
}

// maxWorktreeStartPoint bounds StartAgent.worktree_start_point.
const maxWorktreeStartPoint = 255

// worktreeStartCommit returns the commit from which a new worktree branch starts in the checkout
// at dir: the head of the local branch that startPoint names, the commit that startPoint names in
// full, or, without a start point, the commit that the checkout holds. A start point that is
// neither, or names nothing in the checkout, is errWorktreeRefused. A start point is never read
// as a remote branch, a tag or an expression of Git.
//
// A branch is read with show-ref, which accepts only the exact reference refs/heads/<point>.
// rev-parse would also try refs/refs/heads/<point> and refs/tags/refs/heads/<point>. A full commit
// name has the length of the repository's object format, because Git reads 40 characters in a
// SHA-256 repository as an abbreviated name.
func worktreeStartCommit(ctx context.Context, git, dir string, startPoint *string) (string, error) {
	if startPoint == nil {
		return worktreeGitOutput(ctx, git, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	}
	point := *startPoint
	if len(point) > maxWorktreeStartPoint {
		return "", worktreeFailure(ctx)
	}
	var name string
	switch {
	case fullCommitName(point):
		format, err := worktreeGitOutput(ctx, git, dir, "rev-parse", "--show-object-format")
		if err != nil || len(point) != objectNameLength(format) {
			return "", worktreeFailure(ctx)
		}
		name = point
	case validWorktreeBranch(ctx, git, point):
		object, err := worktreeGitOutput(ctx, git, dir, "show-ref", "--verify", "--hash", "refs/heads/"+point)
		if err != nil || !fullCommitName(object) {
			return "", worktreeFailure(ctx)
		}
		name = object
	default:
		return "", worktreeFailure(ctx)
	}
	commit, err := worktreeGitOutput(ctx, git, dir, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	return commit, nil
}

// fullCommitName accepts the full hexadecimal name of an object in SHA-1 or SHA-256, in lower case.
func fullCommitName(name string) bool {
	if len(name) != 40 && len(name) != 64 {
		return false
	}
	for _, c := range name {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// objectNameLength is the length of a full object name in the object format that Git names, or 0
// for a format that the runner does not know.
func objectNameLength(format string) int {
	switch format {
	case "sha1":
		return 40
	case "sha256":
		return 64
	}
	return 0
}

// worktreeRemoveLimit bounds the removal of one worktree. A removal that takes longer is
// abandoned, and the worktree counts as kept. Tests shorten it.
var worktreeRemoveLimit = 30 * time.Second

// ownWorktreePath returns the folder of agentID's worktree: the folder named after the agent in
// the resolved folder worktrees of the workspace. It is empty when that folder cannot be resolved.
func ownWorktreePath(workspace, agentID string) string {
	if !validWorktreeFolderName(agentID) || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return ""
	}
	parent, err := filepath.EvalSymlinks(filepath.Join(workspace, worktreesFolder))
	if err != nil {
		return ""
	}
	return filepath.Join(parent, agentID)
}

// FolderPreviews stops the previews that run in a folder which the runner is about to remove.
type FolderPreviews interface {
	// Runs reports whether a preview runs or starts in the folder.
	Runs(folder string) bool
	// Leave stops them, waits until their processes ended, and lets no other preview start in the
	// folder until the returned function runs.
	Leave(ctx context.Context, folder string) (func(), error)
}

// releaseWorktree removes the worktree of agentID at path at the release of startID that ended
// with reason, and reports whether it is gone. From stage 1 the worktree
// stays while another start still claims it, such as a worker that works in its lead's worktree
// beside the lead. mu guards claims, and releaseWorktree takes it only to read and mark the
// claims, never while Git runs.
//
// A worktree that stayed loses its mark at once. The mark of a removed worktree stays until
// commitRelease retires the start's claim. Otherwise a worker that opened the folder before the
// removal could join it through the releasing start's claim, which lasts until then, and start in
// a deleted folder.
func releaseWorktree(mu *sync.Mutex, claims *checkoutClaims, previews FolderPreviews, workspace, agentID, startID, path string, reason linkv1.AgentReportReason) bool {
	// Both recovery paths resume in the recorded checkout. A direct import
	// cannot recreate an advanced branch from the pinned first-launch commit.
	if reason == reasonMachineRestarted || reason == reasonRunnerUpdated {
		return false
	}
	if own := ownWorktreePath(workspace, agentID); own == "" || path != own {
		return false
	}
	mu.Lock()
	free := claims.beginRemoval(startID, path)
	mu.Unlock()
	if !free {
		return false
	}
	removed := removeWorktree(previews, workspace, agentID, path)
	if !removed {
		mu.Lock()
		claims.endRemoval(startID)
		mu.Unlock()
	}
	return removed
}

// removeWorktree removes agentID's worktree at path and reports whether it is gone.
//
// It removes only the agent's own folder in the workspace, and only when Git lists that folder as
// a linked worktree of the repository that the folder belongs to. It runs Git's removal without
// the option that forces it, so a worktree with a changed or an untracked file stays; ignored
// files do not keep it. The branch is never deleted. A removal that takes longer than
// worktreeRemoveLimit is abandoned, and the worktree counts as kept.
//
// Git refuses that removal for every worktree that holds a submodule. Such a worktree is removed
// with Git's force option only when submoduleWorkSafe finds no work that the removal would lose.
//
// A preview that runs in the worktree ends before the removal. In a worktree that stays because it
// holds work, it keeps running.
func removeWorktree(previews FolderPreviews, workspace, agentID, path string) bool {
	own := ownWorktreePath(workspace, agentID)
	if own == "" || path != own {
		return false
	}
	git := worktreeGit()
	if info, err := os.Lstat(path); git == "" || err != nil || !info.IsDir() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreeRemoveLimit)
	defer cancel()
	root, err := worktreeGitPath(ctx, git, path, "--show-toplevel")
	if err != nil || root != path {
		return false
	}
	gitDir, err := worktreeGitPath(ctx, git, path, "--git-dir")
	if err != nil {
		return false
	}
	commonDir, err := worktreeGitPath(ctx, git, path, "--git-common-dir")
	if err != nil || commonDir == gitDir || !filepath.IsAbs(commonDir) {
		// The folder is the main checkout of a repository, not a linked worktree.
		return false
	}
	unlock, err := folders.LockWorktreeRepository(ctx, commonDir)
	if err != nil {
		return false
	}
	defer unlock()
	listed, err := worktreeGitOutput(ctx, git, commonDir, "worktree", "list", "--porcelain", "-z")
	if err != nil || !worktreeListed(listed, path) {
		return false
	}
	// Only release our own lock. A dirty tree, a submodule or a failed
	// removal must leave the checkout protected against a sibling prune.
	lock := filepath.Join(gitDir, "locked")
	if info, err := os.Lstat(lock); err == nil {
		if !info.Mode().IsRegular() || info.Size() > 256 {
			return false
		}
		if data, err := os.ReadFile(lock); err != nil || strings.TrimSpace(string(data)) != worktreeLockReason {
			return false
		}
		if _, err := worktreeGitOutput(ctx, git, commonDir, "worktree", "unlock", path); err != nil {
			return false
		}
		defer func() {
			if _, err := os.Lstat(path); err == nil {
				guard, cancel := context.WithTimeout(context.Background(), worktreeRemoveLimit)
				defer cancel()
				_ = protectWorktree(guard, git, path)
			}
		}()
	} else if !os.IsNotExist(err) {
		return false
	}
	if previews != nil {
		if previews.Runs(path) && !worktreeRemovable(ctx, git, path, gitDir) {
			return false
		}
		done, err := previews.Leave(ctx, path)
		if err != nil {
			return false
		}
		defer done()
	}
	if _, err := worktreeGitOutput(ctx, git, commonDir, "worktree", "remove", path); err != nil {
		// A single force option still refuses a locked worktree.
		if !submoduleWorkSafe(ctx, git, path, gitDir) {
			return false
		}
		if _, err := worktreeGitOutput(ctx, git, commonDir, "worktree", "remove", "--force", path); err != nil {
			return false
		}
	}
	_, err = os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

const (
	// maxWorktreeIndexListing bounds the listing of a worktree's index that names its submodules.
	maxWorktreeIndexListing   = 16 << 20
	maxWorktreeSubmodules     = 256
	maxWorktreeSubmoduleDepth = 8
	maxWorktreeModuleFolders  = 4096
)

// worktreeRemovable reports whether Git would remove the worktree at path, before anything in it stops.
func worktreeRemovable(ctx context.Context, git, path, gitDir string) bool {
	if _, err := os.Lstat(filepath.Join(gitDir, "modules")); !errors.Is(err, os.ErrNotExist) {
		return submoduleWorkSafe(ctx, git, path, gitDir)
	}
	return worktreeUnchanged(ctx, git, path)
}

// worktreeUnchanged is Git's own check of a removal: no changed and no untracked file.
func worktreeUnchanged(ctx context.Context, git, path string) bool {
	status, err := worktreeGitOutput(ctx, git, path, "status", "--porcelain", "-z", "--ignore-submodules=none", "--untracked-files=normal")
	return err == nil && status == ""
}

// submoduleWorkSafe reports whether the worktree at path holds at least one submodule and a
// forced removal of it loses no work. That is the case when:
//
//   - Git's own check of a removal finds no change: no changed or untracked file in the worktree
//     and in its submodules, and every submodule at the commit that the worktree records;
//   - every commit that a populated submodule's references or HEAD reach is also on one of the
//     submodule's remote-tracking branches, so a local branch, a tag or a stash only there
//     keeps the worktree;
//   - every repository in the worktree's own folder of submodules, which the removal deletes, is
//     the Git folder of a submodule that passed the check above.
//
// gitDir is the worktree's own Git folder. Each check that cannot be completed keeps the worktree.
func submoduleWorkSafe(ctx context.Context, git, path, gitDir string) bool {
	if !worktreeUnchanged(ctx, git, path) {
		return false
	}
	checked := make(map[string]bool)
	if !submodulesWorkSafe(ctx, git, path, 0, checked) {
		return false
	}
	modules := filepath.Join(gitDir, "modules")
	if _, err := os.Lstat(modules); errors.Is(err, os.ErrNotExist) {
		return len(checked) > 0
	} else if err != nil {
		return false
	}
	return moduleFoldersChecked(modules, checked) && len(checked) > 0
}

// submodulesWorkSafe checks each populated submodule of the checkout at root, and the submodules
// inside it, and adds the resolved Git folder of each to checked.
func submodulesWorkSafe(ctx context.Context, git, root string, depth int, checked map[string]bool) bool {
	if depth >= maxWorktreeSubmoduleDepth {
		return false
	}
	listing, err := worktreeGitOutputLimit(ctx, git, root, maxWorktreeIndexListing, "ls-files", "-z", "--stage")
	if err != nil {
		return false
	}
	for entry := range strings.SplitSeq(listing, "\x00") {
		fields, name, found := strings.Cut(entry, "\t")
		if !found || !strings.HasPrefix(fields, "160000 ") {
			continue
		}
		if !filepath.IsLocal(name) {
			return false
		}
		sub := filepath.Join(root, name)
		if _, err := os.Lstat(filepath.Join(sub, ".git")); errors.Is(err, os.ErrNotExist) {
			// The submodule is not populated, so the worktree holds none of its work.
			continue
		} else if err != nil {
			return false
		}
		top, err := worktreeGitPath(ctx, git, sub, "--show-toplevel")
		if err != nil || top != sub {
			return false
		}
		subGit, err := worktreeGitOutput(ctx, git, sub, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return false
		}
		if subGit, err = filepath.EvalSymlinks(subGit); err != nil || checked[subGit] {
			return false
		}
		local, err := worktreeGitOutput(ctx, git, sub, "rev-list", "--max-count=1", "--all", "--not", "--remotes")
		if err != nil || local != "" {
			return false
		}
		checked[subGit] = true
		if len(checked) > maxWorktreeSubmodules || !submodulesWorkSafe(ctx, git, sub, depth+1, checked) {
			return false
		}
	}
	return ctx.Err() == nil
}

// moduleFoldersChecked reports whether every repository below modules is a Git folder in
// checked. A link, or a folder that cannot be read, fails.
func moduleFoldersChecked(modules string, checked map[string]bool) bool {
	resolved, err := filepath.EvalSymlinks(modules)
	if err != nil {
		return false
	}
	folders := 0
	var walk func(dir string) bool
	walk = func(dir string) bool {
		if folders++; folders > maxWorktreeModuleFolders {
			return false
		}
		if info, err := os.Lstat(filepath.Join(dir, "HEAD")); err == nil && info.Mode().IsRegular() {
			// A repository: its own submodules live in its folder modules.
			if !checked[dir] {
				return false
			}
			nested := filepath.Join(dir, "modules")
			if info, err := os.Lstat(nested); errors.Is(err, os.ErrNotExist) {
				return true
			} else if err != nil || !info.IsDir() {
				return false
			}
			return walk(nested)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		for _, entry := range entries {
			info, err := os.Lstat(filepath.Join(dir, entry.Name()))
			if err != nil || !info.IsDir() {
				// A file or a link outside a repository is nothing that Git made here.
				return false
			}
			if !walk(filepath.Join(dir, entry.Name())) {
				return false
			}
		}
		return true
	}
	return walk(resolved)
}

// worktreeListed reports whether the output of `git worktree list --porcelain -z` names path.
func worktreeListed(listed, path string) bool {
	for field := range strings.SplitSeq(listed, "\x00") {
		if field == "worktree "+path {
			return true
		}
	}
	return false
}

// reusableWorktree reports whether target is the root of a worktree of the repository whose
// common Git folder is commonDir, with branch checked out.
func reusableWorktree(ctx context.Context, git, target, branch, commonDir string) bool {
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() {
		return false
	}
	root, err := worktreeGitPath(ctx, git, target, "--show-toplevel")
	if err != nil || root != target {
		return false
	}
	common, err := worktreeGitPath(ctx, git, target, "--git-common-dir")
	if err != nil || common != commonDir {
		return false
	}
	head, err := worktreeGitOutput(ctx, git, target, "symbolic-ref", "--quiet", "HEAD")
	return err == nil && head == "refs/heads/"+branch
}

// validWorktreeBranch follows Git's rules for a branch name, at most 255 bytes. A name that Git
// would read as an option or as HEAD is refused as well.
func validWorktreeBranch(ctx context.Context, git, branch string) bool {
	if branch == "" || len(branch) > maxWorktreeBranchBytes || !utf8.ValidString(branch) ||
		strings.HasPrefix(branch, "-") || branch == "HEAD" {
		return false
	}
	_, err := worktreeGitOutput(ctx, git, "/", "check-ref-format", "refs/heads/"+branch)
	return err == nil
}

// validWorktreeFolderName accepts an agent identifier that is one plain folder name.
func validWorktreeFolderName(name string) bool {
	return acpIdentifier(name, 255) && utf8.ValidString(name) && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && !strings.HasPrefix(name, "-")
}

func folderWithinWorktree(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// worktreeFailure keeps the end of the start's limit apart from a refusal.
func worktreeFailure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errWorktreeRefused
}

var errWorktreeNoResult = errors.New("Git found no result.")

const maxWorktreeGitOutput = 64 << 10

// worktreeGitPath resolves the single path returned by rev-parse against Git's
// working directory. Older Git versions echo an unknown --path-format option
// to stdout and still report success.
func worktreeGitPath(ctx context.Context, git, dir, option string) (string, error) {
	path, err := worktreeGitOutput(ctx, git, dir, "rev-parse", option)
	if err != nil {
		return "", err
	}
	if path == "" || strings.ContainsAny(path, "\x00\r\n") {
		return "", errWorktreeRefused
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path), nil
}

// worktreeGitOutput runs one Git command in dir with a clean environment: no global or system
// configuration, no hooks, no file system monitor and no network protocol. It returns the trimmed
// standard output. Exit status 1 without a diagnostic is errWorktreeNoResult.
func worktreeGitOutput(ctx context.Context, git, dir string, args ...string) (string, error) {
	return worktreeGitOutputLimit(ctx, git, dir, maxWorktreeGitOutput, args...)
}

// worktreeGitOutputLimit is worktreeGitOutput with limit bytes of output at most.
func worktreeGitOutputLimit(ctx context.Context, git, dir string, limit int, args ...string) (string, error) {
	return worktreeGitRun(ctx, git, dir, limit, nil, args...)
}

// worktreeGitInput is worktreeGitOutput with the input of the command.
func worktreeGitInput(ctx context.Context, git, dir string, input io.Reader, args ...string) (string, error) {
	return worktreeGitRun(ctx, git, dir, maxWorktreeGitOutput, input, args...)
}

func worktreeGitRun(ctx context.Context, git, dir string, limit int, input io.Reader, args ...string) (string, error) {
	prefix := []string{"--no-optional-locks",
		"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + worktreeGitNull,
		"-c", "core.untrackedCache=false", "-c", "core.commitGraph=false"}
	cmd := exec.CommandContext(ctx, git, append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + filepath.Dir(git), "HOME=" + worktreeGitNull, "XDG_CONFIG_HOME=" + worktreeGitNull, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + worktreeGitNull, "GIT_CONFIG_GLOBAL=" + worktreeGitNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0",
	}
	stdout, stderr := limitedWorktreeOutput{limit: limit}, limitedWorktreeOutput{limit: maxWorktreeGitOutput}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, &stdout, &stderr
	err := runWorktreeGit(cmd)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && stderr.Len() == 0 {
		return "", errWorktreeNoResult
	}
	if err != nil {
		return "", errWorktreeRefused
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

type limitedWorktreeOutput struct {
	bytes.Buffer
	limit int
}

func (out *limitedWorktreeOutput) Write(p []byte) (int, error) {
	if len(p) > out.limit-out.Len() {
		return 0, errWorktreeRefused
	}
	return out.Buffer.Write(p)
}

var errUncommittedBase = errors.New("The repository has files but no commit. Commit the files or move them out before starting a project.")

// The initial read and the recheck must see the same base as the writer.
// An unborn repository can only be initialized in its primary checkout.
func openProjectSource(ctx context.Context, source string, target *linkv1.FolderTarget, prepare bool) (*folders.Reserved, linkv1.AgentReportReason, error) {
	if !prepare || target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED || len(target.GetRootCommits()) > 0 {
		return folders.OpenAttached(ctx, source, target)
	}
	unlock, err := folders.LockWorktreeRepository(ctx, filepath.Join(source, ".git"))
	if err != nil {
		return nil, startupReason(err), err
	}
	defer unlock()
	lead, reason, err := folders.OpenAttached(ctx, source, target)
	if lead == nil || !lead.Unborn {
		return lead, reason, err
	}
	err = ensureProjectBase(ctx, lead)
	lead.Dir.Close()
	if err != nil {
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, err
	}
	return folders.OpenAttached(ctx, source, target)
}

func ensureProjectBase(ctx context.Context, lead *folders.Reserved) error {
	git := worktreeGit()
	if git == "" || lead.Branch == nil || !validWorktreeBranch(ctx, git, *lead.Branch) {
		return errWorktreeRefused
	}
	ref := "refs/heads/" + *lead.Branch
	exists := func() bool {
		_, err := projectGit(ctx, git, lead.Path, nil, "rev-parse", "--verify", ref+"^{commit}")
		return err == nil
	}
	if exists() {
		return nil
	}
	held, err := lead.Dir.Stat()
	named, pathErr := os.Lstat(lead.Path)
	branch, branchErr := projectGit(ctx, git, lead.Path, nil, "symbolic-ref", "HEAD")
	if err != nil || pathErr != nil || !os.SameFile(held, named) || branchErr != nil || branch != ref || lead.CommonGitFolder() != filepath.Join(lead.Path, ".git") {
		return errWorktreeRefused
	}
	if !folders.EmptyCheckout(lead.Path) {
		return errUncommittedBase
	}
	if err := firstEmptyCommit(ctx, git, lead.Path, ref, false); err != nil && !exists() {
		return err
	}
	return nil
}
