package serve

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

func TestGitRemoteServiceReplaysSettledFetch(t *testing.T) {
	// Serial. This case changes the process environment.
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	worktree := filepath.Join(root, "worktrees", "agent")
	remote := filepath.Join(root, "remote.git")
	main := filepath.Join(root, "repo")
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = testgit.Env()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(root, "init", "-q", "-b", "main", main)
	run(main, "config", "user.name", "Owner")
	run(main, "config", "user.email", "owner@example.invalid")
	run(main, "config", "commit.gpgSign", "false")
	run(main, "commit", "-qm", "First commit.", "--allow-empty")
	run(root, "init", "-q", "--bare", remote)
	run(main, "remote", "add", "upstream", remote)
	run(main, "push", "-q", "upstream", "HEAD:refs/heads/topic")
	run(main, "worktree", "add", "-qb", "lead", worktree)
	run(worktree, "branch", "--set-upstream-to=upstream/topic")
	head := run(worktree, "rev-parse", "HEAD")
	nextRemote := func() string {
		run(main, "commit", "-qm", "Advance the remote.", "--allow-empty")
		run(main, "push", "-q", remote, "HEAD:refs/heads/topic")
		return run(main, "rev-parse", "HEAD")
	}
	next := nextRemote()

	server := New(Options{Locator: checkout.Locator{Workspace: root},
		RemoteCredentials: func(context.Context, string, string) (*linkv1.GetPushTokenResponse, error) {
			t.Error("A local remote must use the machine's Git transport.")
			return nil, nil
		}})
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(ctx, stream)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	if !stream.next(t).GetOpen().GetGitRemote() {
		t.Fatal("The service stream did not advertise Git remote operations.")
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	fetch := func(id string, observe bool) *linkv1.GitRemoteResult {
		t.Helper()
		stream.call(&linkv1.MachineCall{CallId: id, CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_GitRemote{GitRemote: &linkv1.GitRemote{
				Operation: linkv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH, OperationId: callID(1), ReconcileOnly: observe,
				Spec: &linkv1.GitRemoteSpec{ExpectedHead: head, ExpectedBranch: "lead",
					Upstream: &linkv1.GitUpstream{Remote: "upstream", Ref: "refs/heads/topic"}},
			}}})
		result := stream.next(t).GetReply()
		if result.GetCallId() != id {
			t.Fatalf("The service replied to the wrong call: %v.", result)
		}
		return result.GetGitRemote()
	}
	// A configured remote with pruning enabled must not prune another tracking ref.
	const unrelated = "refs/remotes/upstream/keep"
	run(worktree, "config", "remote.upstream.prune", "true")
	run(worktree, "update-ref", unrelated, head)
	const tracking = "refs/remotes/upstream/topic"
	if got := fetch(callID(1), false); got.GetState() != checkout.RemoteSucceeded || got.GetHead() != head ||
		run(worktree, "rev-parse", tracking) != next || run(worktree, "rev-parse", unrelated) != head {
		t.Fatalf("Fetch returned %v and must update only the selected tracking ref.", got)
	}
	_ = nextRemote()
	if got := fetch(callID(2), true); got.GetState() != checkout.RemoteSucceeded || got.GetHead() != head ||
		run(worktree, "rev-parse", tracking) != next {
		t.Fatalf("Reconciliation returned %v and must leave the first tracking result in place.", got)
	}
	gitDir := run(worktree, "rev-parse", "--absolute-git-dir")
	if _, err := os.Stat(filepath.Join(gitDir, "FETCH_HEAD")); !os.IsNotExist(err) {
		t.Fatalf("The worktree contains a FETCH_HEAD file: %v.", err)
	}
}
