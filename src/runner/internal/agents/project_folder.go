package agents

import (
	"bytes"
	"context"
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
)

// projectsFolder is the folder of the runner's workspace that holds the private folders of projects
// without a repository. A scan for repositories skips it by its leading dot.
const projectsFolder = ".projects"

// projectPath returns the path of the folder that a start names. A path is returned as it is. The
// name of a project's private folder is the path of that folder, which is made at its first use.
func projectPath(ctx context.Context, workspace, name string) (string, error) {
	project, ok := projectfolder.Project(name)
	if !ok {
		return name, nil
	}
	git := worktreeGit()
	if git == "" || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return "", worktreeFailure(ctx)
	}
	parent := filepath.Join(workspace, projectsFolder)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", worktreeFailure(ctx)
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", worktreeFailure(ctx)
	}
	path := filepath.Join(parent, project)
	unlock, err := lockWorktreeRepository(ctx, path)
	if err != nil {
		return "", err
	}
	defer unlock()
	body, commit := projectfolder.FirstCommit()
	branch := "refs/heads/" + projectfolder.MainBranch
	if head, err := worktreeGitOutput(ctx, git, path, "rev-parse", "--verify", branch); err == nil && head == commit {
		return path, nil
	}
	// A machine that stopped while it made the folder makes it again. Every step can be repeated.
	if err := os.Mkdir(path, 0o700); err != nil && !os.IsExist(err) {
		return "", worktreeFailure(ctx)
	}
	if _, err := worktreeGitOutput(ctx, git, path, "init", "--quiet", "--template=", "--object-format=sha1",
		"--initial-branch="+projectfolder.MainBranch); err != nil {
		return "", worktreeFailure(ctx)
	}
	if _, err := worktreeGitInput(ctx, git, path, nil, "hash-object", "-w", "-t", "tree", "--stdin"); err != nil {
		return "", worktreeFailure(ctx)
	}
	stored, err := worktreeGitInput(ctx, git, path, bytes.NewReader(body), "hash-object", "-w", "-t", "commit", "--stdin")
	if err != nil || stored != commit {
		return "", worktreeFailure(ctx)
	}
	if _, err := worktreeGitOutput(ctx, git, path, "update-ref", branch, commit); err != nil {
		return "", worktreeFailure(ctx)
	}
	return path, nil
}
