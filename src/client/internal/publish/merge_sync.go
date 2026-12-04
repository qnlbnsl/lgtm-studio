package publish

import (
	"context"
	"os/exec"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// FastForwardGitHubMerge updates a clean main checkout to the exact commit GitHub merged.
func FastForwardGitHubMerge(ctx context.Context, dir, target string, sync *linkv1.GitHubMergeSync, credentials *linkv1.GetPushTokenResponse) linkv1.MergeRefusal {
	const failed = linkv1.MergeRefusal_MERGE_REFUSAL_FAILED
	commit := sync.GetCommit()
	if !objectID(commit) || credentials.GetMachineCredentials() ||
		!strings.EqualFold(sync.GetRepository(), credentials.GetRepository()) {
		return failed
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return failed
	}
	repo := repository{dir: dir, git: git, env: environment()}
	if !repo.validBranch(ctx, target) {
		return failed
	}
	remote, err := repo.remote(ctx, credentials)
	if err != nil {
		return failed
	}
	if err := remote.repo.gitCommand(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules",
		"--", remote.destination, commit).Run(); err != nil {
		return failed
	}
	branch, err := repo.output(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || branch != "refs/heads/"+target {
		return linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_BUSY
	}
	status, err := repo.output(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return failed
	}
	if status != "" {
		return linkv1.MergeRefusal_MERGE_REFUSAL_NOT_CLEAN
	}
	if err := repo.gitCommand(ctx, "merge-base", "--is-ancestor", "HEAD", commit).Run(); err != nil {
		return linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT
	}
	if err := repo.gitCommand(ctx, "merge", "--ff-only", "--no-edit", "--no-stat", commit).Run(); err != nil {
		return failed
	}
	return linkv1.MergeRefusal_MERGE_REFUSAL_UNSPECIFIED
}
