package checkout

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestGitRemoteFetchAndPull(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	worktree := f.open(t, f.worktree)
	before := run(t, f.worktree, "rev-parse", "HEAD")
	remote := t.TempDir()
	run(t, remote, "init", "-q", "--bare")
	run(t, f.main, "remote", "add", "upstream", remote)
	run(t, f.main, "push", "-q", "upstream", "HEAD:refs/heads/topic")
	run(t, f.worktree, "branch", "--set-upstream-to=upstream/topic")
	write(t, filepath.Join(f.main, "remote.txt"), "fetched\n")
	run(t, f.main, "add", "remote.txt")
	run(t, f.main, "commit", "-qm", "advance")
	tip := run(t, f.main, "rev-parse", "HEAD")
	run(t, f.main, "push", "-q", remote, "HEAD:refs/heads/topic")

	spec := &linkv1.GitRemoteSpec{ExpectedBranch: "lead", ExpectedHead: before,
		Upstream: &linkv1.GitUpstream{Remote: "upstream", Ref: "refs/heads/topic"}}
	req := &linkv1.GitRemote{Spec: spec, Operation: linkv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH}
	read, err := worktree.Status(ctx, &linkv1.GitStatus{})
	if err != nil || read.GetUpstream().GetRef() != "refs/heads/topic" || read.GetUpstream().GetRemote() != "upstream" {
		t.Fatalf("Status must expose the configured upstream. Got %v, %v.", read, err)
	}
	marker := filepath.Join(f.worktree, "untracked.txt")
	write(t, marker, "keep\n")
	transfer := func(_ context.Context, target RemoteTarget, observe bool) (string, linkv1.GitRemoteState) {
		if observe {
			return tip, RemoteSucceeded
		}
		run(t, f.worktree, "fetch", "--no-write-fetch-head", remote, "+"+target.Ref+":"+target.Tracking)
		return run(t, f.worktree, "rev-parse", target.Tracking), RemoteSucceeded
	}
	if got := worktree.RunRemote(ctx, req, transfer); got.GetState() != RemoteSucceeded ||
		run(t, f.worktree, "rev-parse", "refs/remotes/upstream/topic") != tip ||
		run(t, f.worktree, "rev-parse", "HEAD") != before {
		t.Fatalf("Fetch must update only the tracking reference. Got %v.", got)
	}
	req.Operation = linkv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PULL
	noTransfer := func(context.Context, RemoteTarget, bool) (string, linkv1.GitRemoteState) {
		t.Fatal("A refused operation must leave the remote untouched.")
		return "", RemoteFailed
	}
	if got := worktree.RunRemote(ctx, req, noTransfer); got.GetState() != RemoteDirty {
		t.Fatalf("Pull with untracked changes returned %v.", got)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	gitDir := run(t, f.worktree, "rev-parse", "--absolute-git-dir")
	write(t, filepath.Join(gitDir, "MERGE_HEAD"), tip+"\n")
	if got := worktree.RunRemote(ctx, req, noTransfer); got.GetState() != RemoteBusy {
		t.Fatalf("Pull during a merge returned %v.", got)
	}
	if err := os.Remove(filepath.Join(gitDir, "MERGE_HEAD")); err != nil {
		t.Fatal(err)
	}
	req.ReconcileOnly = true
	if got := worktree.RunRemote(ctx, req, transfer); got.GetState() != RemoteUnknown ||
		run(t, f.worktree, "rev-parse", "HEAD") != before {
		t.Fatalf("Checking an unapplied pull must never advance the head. Got %v.", got)
	}
	req.ReconcileOnly = false
	if got := worktree.RunRemote(ctx, req, transfer); got.GetState() != RemoteSucceeded || got.GetHead() != tip ||
		run(t, f.worktree, "rev-parse", "HEAD") != tip {
		t.Fatalf("Pull must fast-forward to the fetched commit. Got %v.", got)
	}
	if got := worktree.RunRemote(ctx, req, noTransfer); got.GetState() != RemoteChanged {
		t.Fatalf("Pull with a stale head returned %v.", got)
	}
	spec.ExpectedHead = tip
	spec.Upstream.Ref = "refs/heads/wrong"
	if got := worktree.RunRemote(ctx, req, noTransfer); got.GetState() != RemoteChanged {
		t.Fatalf("Pull with the wrong upstream returned %v.", got)
	}
	spec.Upstream.Ref = "refs/heads/topic"
	if got := f.open(t, f.main).RunRemote(ctx, req, noTransfer); got.GetState() != RemoteProtected {
		t.Fatalf("Remote operation in the main checkout returned %v.", got)
	}
	run(t, f.worktree, "reset", "--hard", before)
	run(t, f.worktree, "commit", "--allow-empty", "-qm", "diverge")
	spec.ExpectedHead = run(t, f.worktree, "rev-parse", "HEAD")
	if got := worktree.RunRemote(ctx, req, transfer); got.GetState() != RemoteDiverged ||
		run(t, f.worktree, "rev-parse", "HEAD") != spec.ExpectedHead {
		t.Fatalf("Pull must leave divergent commits unchanged. Got %v.", got)
	}
}
