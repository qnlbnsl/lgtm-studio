package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// worktreesFolder is the folder of the client's workspace that holds the worktrees of workers.
// Each worktree is the folder named after its agent inside it.
const worktreesFolder = "worktrees"

const maxWorktreeBranchBytes = 255

var errWorktreeRefused = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED)

// worktreeGit finds the Git program for worktrees. Tests replace it.
var worktreeGit = findWorktreeGit

// openWorktree prepares the checkout of a start with StartAgent.worktree_branch.
//
// It opens the lead's checkout that resolved_path and first_commit name, with the checks of
// sprint 5, and reads it without claiming it. It then makes the worktree of the branch in the
// folder named after the agent under the workspace, closes the lead's checkout, and opens the
// worktree with the same checks. The caller claims the returned checkout as the start's own, and
// AgentStarted reports its Path as worktree_path.
//
// The reason is FOLDER_MISSING or FOLDER_CHANGED when the lead's checkout fails its checks,
// WORKTREE_REFUSED when the worktree cannot be made, and START_TIMED_OUT when ctx ended.
func openWorktree(ctx context.Context, workspace, agentID string, request *linkv1.StartAgent) (*folders.Reserved, linkv1.AgentReportReason) {
	lead, reason := folders.OpenReserved(ctx, request.GetResolvedPath(), request.FirstCommit)
	if lead == nil {
		return nil, reason
	}
	path, err := makeWorktree(ctx, workspace, agentID, request.GetWorktreeBranch(), lead)
	_ = lead.Dir.Close()
	if err != nil {
		return nil, startupReason(err)
	}
	// The worktree shares the lead's history, so its first commit is the lead's.
	checkout, reason := folders.OpenReserved(ctx, path, request.FirstCommit)
	if checkout == nil {
		if ctx.Err() != nil {
			return nil, startupReason(ctx.Err())
		}
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED
	}
	return checkout, reason
}

// makeWorktree makes the worktree of branch for agentID and returns its resolved path.
//
// When the branch exists and no other worktree holds it, the worktree checks it out. When it does
// not exist, the worktree creates it from the commit that the lead's checkout holds now. Git
// itself refuses a branch that another worktree, or the lead's checkout, holds. An unborn lead
// has no commit to start from and is refused. A folder of the agent that already holds a
// worktree of the same repository on the same branch, left by an earlier start of the agent, is
// used again. Any other folder at that place is refused.
func makeWorktree(ctx context.Context, workspace, agentID, branch string, lead *folders.Reserved) (string, error) {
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

	commonDir, err := worktreeGitOutput(ctx, git, lead.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	if _, err := os.Lstat(target); err == nil {
		if reusableWorktree(ctx, git, target, branch, commonDir) {
			return target, nil
		}
		return "", worktreeFailure(ctx)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", worktreeFailure(ctx)
	}

	ref := "refs/heads/" + branch
	switch _, err := worktreeGitOutput(ctx, git, lead.Path, "show-ref", "--verify", "--quiet", ref); {
	case err == nil:
		_, err = worktreeGitOutput(ctx, git, lead.Path, "worktree", "add", "--quiet", target, branch)
	case errors.Is(err, errWorktreeNoResult):
		var commit string
		commit, err = worktreeGitOutput(ctx, git, lead.Path, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
		if err == nil {
			_, err = worktreeGitOutput(ctx, git, lead.Path, "worktree", "add", "--quiet", "-b", branch, target, commit)
		}
	}
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	if !reusableWorktree(ctx, git, target, branch, commonDir) {
		return "", worktreeFailure(ctx)
	}
	return target, nil
}

// reusableWorktree reports whether target is the root of a worktree of the repository whose
// common Git folder is commonDir, with branch checked out.
func reusableWorktree(ctx context.Context, git, target, branch, commonDir string) bool {
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() {
		return false
	}
	root, err := worktreeGitOutput(ctx, git, target, "rev-parse", "--path-format=absolute", "--show-toplevel")
	if err != nil || root != target {
		return false
	}
	common, err := worktreeGitOutput(ctx, git, target, "rev-parse", "--path-format=absolute", "--git-common-dir")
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
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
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

// worktreeGitOutput runs one Git command in dir with a clean environment: no global or system
// configuration, no hooks, no file system monitor and no network protocol. It returns the trimmed
// standard output. Exit status 1 without a diagnostic is errWorktreeNoResult.
func worktreeGitOutput(ctx context.Context, git, dir string, args ...string) (string, error) {
	prefix := []string{"--no-optional-locks",
		"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.untrackedCache=false", "-c", "core.commitGraph=false"}
	cmd := exec.CommandContext(ctx, git, append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + filepath.Dir(git), "HOME=" + os.DevNull, "XDG_CONFIG_HOME=" + os.DevNull, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + os.DevNull, "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0",
	}
	var stdout, stderr limitedWorktreeOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	cmd.WaitDelay = time.Second
	err := cmd.Run()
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

type limitedWorktreeOutput struct{ bytes.Buffer }

func (out *limitedWorktreeOutput) Write(p []byte) (int, error) {
	if len(p) > maxWorktreeGitOutput-out.Len() {
		return 0, errWorktreeRefused
	}
	return out.Buffer.Write(p)
}

// findWorktreeGit returns the resolved absolute path of the Git program on the client's search
// path, or an empty string.
func findWorktreeGit() string {
	path, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}
