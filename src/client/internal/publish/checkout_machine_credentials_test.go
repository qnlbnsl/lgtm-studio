package publish

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCheckoutPushUsesMachineCredentials(t *testing.T) {
	t.Parallel()
	main, remote := pushFixture(t)
	workspace := filepath.Join(filepath.Dir(main), "workspace")
	worktree := filepath.Join(workspace, "worktrees", "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b")
	fixtureGit(t, main, "remote", "add", "upstream", remote)
	fixtureGit(t, main, "push", "upstream", "HEAD:refs/heads/topic")
	fixtureGit(t, main, "worktree", "add", "-b", "lead", worktree)
	fixtureGit(t, worktree, "branch", "--set-upstream-to=upstream/topic")
	fixtureGit(t, worktree, "commit", "--allow-empty", "-m", "advance")
	head := fixtureGit(t, worktree, "rev-parse", "HEAD")
	locator := checkout.Locator{Workspace: workspace, StateDir: t.TempDir()}
	req := &linkv1.PushCheckout{ResolvedPath: worktree, OperationId: "machine-push",
		Spec: &linkv1.GitRemoteSpec{ExpectedBranch: "lead", ExpectedHead: head,
			Upstream: &linkv1.GitUpstream{Remote: "upstream", Ref: "refs/heads/topic"}}}
	result := PushCheckout(t.Context(), locator, req, "test machine", nil)
	if result.GetGitRemote().GetState() != checkout.RemoteSucceeded ||
		fixtureGit(t, remote, "rev-parse", "refs/heads/topic") != head {
		t.Fatalf("A worktree with a configured remote could not push: %v.", result)
	}

	fixtureGit(t, worktree, "commit", "--allow-empty", "-m", "another change")
	req.OperationId = "machine-rejected-push"
	req.Spec.ExpectedHead = fixtureGit(t, worktree, "rev-parse", "HEAD")
	hook := filepath.Join(remote, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nprintf '%s\\n' 'Release check refused this branch.' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	result = PushCheckout(t.Context(), locator, req, "test machine", nil)
	if result.GetGitRemote().GetState() != checkout.RemoteFailed ||
		!strings.Contains(result.GetFailure(), "Release check refused this branch.") ||
		fixtureGit(t, remote, "rev-parse", "refs/heads/topic") != head {
		t.Fatalf("The Git rejection must explain the failure and leave the remote unchanged: %v.", result)
	}
}
