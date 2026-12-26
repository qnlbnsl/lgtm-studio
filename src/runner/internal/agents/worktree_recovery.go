package agents

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// Worktree locks protect registrations when Git runs in a sandbox that
// cannot see sibling folders. They do not prevent edits or commits.
const worktreeLockReason = "LGTM Studio managed checkout"

var (
	errRepairIdentity = errors.New("Studio could not verify this managed checkout against the assigned repository and branch. Keep the folder and report the mismatch.")
	errRepairDirty    = errors.New("The files do not match the assigned commit. Studio left the checkout untouched. Preserve the changes before recovery.")
	errRepairConflict = errors.New("Another checkout holds this branch or registration. Keep both folders and report the conflict.")
)

func protectWorktree(ctx context.Context, git, path string) error {
	dir, err := worktreeGitPath(ctx, git, path, "--git-dir")
	if err != nil {
		return err
	}
	if info, err := os.Lstat(filepath.Join(dir, "locked")); err == nil && info.Mode().IsRegular() {
		// Never take over an existing user lock.
		return nil
	}
	_, err = worktreeGitOutput(ctx, git, path, "worktree", "lock", "--reason", worktreeLockReason, path)
	return err
}

// recoverCheckout never derives a repository or branch from the broken
// checkout. The runner reopens the original attachment and checks its roots.
func recoverCheckout(ctx context.Context, workspace string, g *linkv1.CheckoutRecovery) (bool, error) {
	git := worktreeGit()
	if git == "" || g == nil || g.WorktreePath == "" || ownWorktreePath(workspace, g.AgentId) != g.WorktreePath ||
		!validWorktreeBranch(ctx, git, g.Branch) || len(g.RepositoryTarget.GetRootCommits()) == 0 {
		return false, errRepairIdentity
	}
	source, err := projectPath(ctx, workspace, g.RepositoryPath, false)
	if err != nil {
		return false, err
	}
	repo, _, err := folders.OpenAttached(ctx, source, folders.OnlyAttached(g.RepositoryTarget))
	if err != nil || repo == nil {
		return false, errRepairIdentity
	}
	defer repo.Dir.Close()
	if len(repo.Roots) == 0 {
		return false, errRepairIdentity
	}
	common, err := worktreeGitPath(ctx, git, repo.Path, "--git-common-dir")
	if err != nil || !filepath.IsAbs(common) {
		return false, errRepairIdentity
	}
	unlock, err := folders.LockWorktreeRepository(ctx, common)
	if err != nil {
		return false, errRepairIdentity
	}
	defer unlock()
	path := g.WorktreePath
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false, errRepairIdentity
	}
	if reusableWorktree(ctx, git, path, g.Branch, common) {
		if protectWorktree(ctx, git, path) != nil {
			return false, errRepairIdentity
		}
		return false, nil
	}

	// Only the precise, missing Git entry of this agent can be rebuilt. A
	// moved checkout, a symlink or a partially damaged entry needs inspection.
	parent := filepath.Join(common, "worktrees")
	admin := filepath.Join(parent, g.AgentId)
	pointer := filepath.Join(path, ".git")
	validPointer := func() bool {
		resolved, e := filepath.EvalSymlinks(common)
		if e != nil || resolved != common {
			return false
		}
		if fi, e := os.Lstat(parent); !os.IsNotExist(e) && (e != nil || !fi.IsDir()) {
			return false
		}
		fi, e := os.Lstat(pointer)
		if e != nil || !fi.Mode().IsRegular() || fi.Size() > 8192 {
			return false
		}
		data, e := os.ReadFile(pointer)
		return e == nil && string(data) == "gitdir: "+filepath.ToSlash(admin)+"\n"
	}
	if !validPointer() {
		return false, errRepairIdentity
	}
	ref := "refs/heads/" + g.Branch
	tip, err := worktreeGitOutput(ctx, git, repo.Path, "show-ref", "--verify", "--hash", ref)
	if err != nil || !fullCommitName(tip) {
		return false, errRepairIdentity
	}
	available := func() bool {
		if _, err := os.Lstat(admin); !os.IsNotExist(err) {
			return false
		}
		listed, e := worktreeGitOutput(ctx, git, repo.Path, "worktree", "list", "--porcelain", "-z")
		if e != nil || worktreeListed(listed, path) {
			return false
		}
		for _, field := range strings.Split(listed, "\x00") {
			if field == "branch "+ref {
				return false
			}
		}
		return true
	}
	if !available() {
		return false, errRepairConflict
	}

	// Build a private index beside the registrations. No checkout, reset,
	// clean or update of the repository's own index is involved.
	tmp, err := os.MkdirTemp(common, "studio-recovery-")
	if err != nil {
		return false, errRepairIdentity
	}
	defer os.RemoveAll(tmp)
	for name, value := range map[string]string{"gitdir": pointer, "commondir": common, "HEAD": "ref: " + ref, "locked": worktreeLockReason} {
		if os.WriteFile(filepath.Join(tmp, name), []byte(filepath.ToSlash(value)+"\n"), 0600) != nil {
			return false, errRepairIdentity
		}
	}
	if _, err = worktreeGitOutput(ctx, git, path, "--git-dir="+tmp, "--work-tree="+path, "read-tree", tip); err != nil {
		return false, errRepairIdentity
	}
	if !matchesIndex(ctx, git, path, tmp) {
		return false, errRepairDirty
	}
	if head, e := worktreeGitOutput(ctx, git, repo.Path, "show-ref", "--verify", "--hash", ref); e != nil || head != tip || !available() {
		return false, errRepairConflict
	}
	// Pruning the final linked checkout can remove the parent as well.
	if e := os.Mkdir(parent, 0700); e != nil && !os.IsExist(e) {
		return false, errRepairIdentity
	}
	if current, e := os.Lstat(path); e != nil || !os.SameFile(info, current) || !validPointer() || ctx.Err() != nil {
		return false, errRepairIdentity
	}
	if os.WriteFile(filepath.Join(tmp, "commondir"), []byte("../..\n"), 0600) != nil || os.Rename(tmp, admin) != nil {
		return false, errRepairIdentity
	}
	if !reusableWorktree(ctx, git, path, g.Branch, common) {
		return false, errRepairIdentity
	}
	return true, nil
}

// Compare the actual bytes without invoking repository clean filters.
// Decline submodules, special files and non-canonical line endings.
func matchesIndex(ctx context.Context, git, path, indexDir string) bool {
	args := []string{"--git-dir=" + indexDir, "--work-tree=" + path, "ls-files", "-z"}
	extra, err := worktreeGitOutput(ctx, git, path, append(args, "--others", "--exclude-standard")...)
	if err != nil || extra != "" {
		return false
	}
	listing, err := worktreeGitOutputLimit(ctx, git, path, maxWorktreeIndexListing, append(args, "--stage")...)
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return false
	}
	defer root.Close()
	for entry := range strings.SplitSeq(listing, "\x00") {
		if entry == "" {
			continue
		}
		meta, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || fields[2] != "0" || ctx.Err() != nil || !matchesBlob(root, name, fields[0], fields[1]) {
			return false
		}
	}
	return true
}

func matchesBlob(root *os.Root, name, mode, id string) bool {
	info, err := root.Lstat(name)
	if err != nil {
		return false
	}
	var sum hash.Hash = sha1.New()
	if len(id) == 64 {
		sum = sha256.New()
	}
	switch mode {
	case "100644", "100755":
		if !info.Mode().IsRegular() || (info.Mode()&0100 != 0) != (mode == "100755") {
			return false
		}
		f, err := root.Open(name)
		if err != nil {
			return false
		}
		defer f.Close()
		fmt.Fprintf(sum, "blob %d\x00", info.Size())
		if n, err := io.Copy(sum, f); err != nil || n != info.Size() {
			return false
		}
	case "120000":
		link, err := root.Readlink(name)
		if err != nil {
			return false
		}
		fmt.Fprintf(sum, "blob %d\x00%s", len(link), link)
	default:
		return false
	}
	return fmt.Sprintf("%x", sum.Sum(nil)) == id
}

// The caller's checkout must be usable before the harness starts. Resume is
// also the recovery path when no live agent is available to call the tool.
func openResumedCheckout(ctx context.Context, workspace, agent string, request *linkv1.StartAgent) (*folders.Reserved, linkv1.AgentReportReason, error) {
	target := request.GetFolderTarget()
	g := request.GetCheckoutRecovery()
	if g == nil {
		return folders.OpenAttached(ctx, request.ResolvedPath, target)
	}
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	if g.AgentId != agent || g.WorktreePath != request.ResolvedPath || target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE ||
		!slices.Equal(target.RootCommits, g.RepositoryTarget.GetRootCommits()) {
		return nil, changed, errRepairIdentity
	}
	checkout, reason, err := folders.OpenAttached(ctx, request.ResolvedPath, target)
	if errors.Is(err, folders.ErrNotGitRepository) {
		if _, err := recoverCheckout(ctx, workspace, g); err != nil {
			return nil, changed, err
		}
		checkout, reason, err = folders.OpenAttached(ctx, request.ResolvedPath, target)
	}
	if err != nil {
		return nil, reason, err
	}
	// Healthy older checkouts can resume even when the original attachment
	// is offline. Protect the registration without rebuilding the index.
	if checkout.Branch == nil || *checkout.Branch != g.Branch ||
		(ownWorktreePath(workspace, agent) == checkout.Path && protectWorktree(ctx, worktreeGit(), checkout.Path) != nil) {
		checkout.Dir.Close()
		return nil, changed, errRepairIdentity
	}
	return checkout, reason, nil
}

// Only the runner consumes the assignment. Neither a keeper nor the agent sees
// the repository path or the target's private folder information.
func (r *Runner) repairToolResult(ctx context.Context, req *linkv1.CallToolRequest, reply *linkv1.CallToolResponse) *linkv1.CallToolResponse {
	target := req.GetRepairCheckout().GetWorkerId()
	if target == "" {
		target = req.AgentId
	}
	g := reply.GetRepairCheckout().GetAssignment()
	const refusal = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST
	if req.GetRepairCheckout() == nil || target == "" || g.GetAgentId() != target {
		return toolsRefusal(refusal, errRepairIdentity)
	}
	changed, err := recoverCheckout(ctx, r.opts.Workspace, g)
	if err != nil {
		return toolsRefusal(refusal, err)
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutResult{Repaired: changed}}}
}
