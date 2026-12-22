package linktest

import (
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// G6 pairs a server and client with a disposable bare repository and a stand-in agent.
// The fixture may take over 20 seconds while it starts and describes that agent.
func TestFinalGapsG6GitRemote(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	if _, err := f.connections.ConnectGitHub(t.Context(), s1RepoKeyed(&webv1.ConnectGitHubRequest{Token: s1RepoGitHubToken})); err != nil {
		t.Fatal(err)
	}
	if err := f.setMode(t, webv1.GithubMode_GITHUB_MODE_TOKEN); err != nil {
		t.Fatal(err)
	}
	remote := f.github.repository("shop")
	const remoteBranch = "refs/heads/paired-topic"
	const tracking = "refs/remotes/origin/paired-topic"
	sprintSevenGit(t, f.checkout, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	project, lead := f.create(t, &webv1.CreateProjectRequest{Goal: "Check worktree Git remote operations."})
	path := f.leadWorktree(t, lead)
	initial := sprintSevenGit(t, path, "rev-parse", "HEAD")
	base := sprintSevenGit(t, remote, "rev-parse", "refs/heads/main")
	sprintSevenGit(t, path, "push", remote, "HEAD:"+remoteBranch)
	sprintSevenGit(t, path, "update-ref", tracking, initial)
	sprintSevenGit(t, path, "branch", "--set-upstream-to=origin/paired-topic")
	git := lgtmv1connect.NewGitServiceClient(f.web, f.server.URL)
	ref := restAAgent(lead)
	status := func(ref *webv1.CheckoutRef) *webv1.GitStatus {
		t.Helper()
		res, err := git.GetGitStatus(t.Context(), connect.NewRequest(&webv1.GetGitStatusRequest{Checkout: ref}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetStatus()
	}
	operate := func(ref *webv1.CheckoutRef, op webv1.GitRemoteOperation) *connect.Request[webv1.OperateGitRemoteRequest] {
		t.Helper()
		current := status(ref)
		if current.GetUpstream() == nil {
			t.Fatal("The Git status did not show the configured upstream.")
		}
		return s1RepoKeyed(&webv1.OperateGitRemoteRequest{
			Checkout: ref, Operation: op, ExpectedBranch: current.GetBranch(),
			ExpectedHead: current.GetHead(), Upstream: current.GetUpstream(),
		})
	}
	call := func(req *connect.Request[webv1.OperateGitRemoteRequest]) *webv1.OperateGitRemoteResponse {
		t.Helper()
		// The client adds its cookie to a request's header when it sends it, so a replay sends a fresh
		// request with the same key and message.
		fresh := connect.NewRequest(req.Msg)
		fresh.Header().Set("Lgtm-Request-Key", req.Header().Get("Lgtm-Request-Key"))
		res, err := git.OperateGitRemote(t.Context(), fresh)
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	probe := filepath.Join(path, "refresh.txt")
	_ = status(ref)
	if err := os.WriteFile(probe, []byte("Observe a local change.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := status(ref)
	if len(fresh.GetChanges()) != 1 || fresh.GetChanges()[0].GetPath() != "refresh.txt" {
		t.Fatalf("Refreshing Git status returned %v.", fresh)
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}

	seed := filepath.Join(t.TempDir(), "seed")
	sprintSevenGit(t, path, "worktree", "add", "--detach", seed, initial)
	pulled := botCommit(t, seed, "from-remote.txt", "Advance the remote.")
	sprintSevenGit(t, seed, "push", remote, "HEAD:"+remoteBranch)
	fetch := operate(ref, webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH)
	fetched := call(fetch)
	if fetched.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED || fetched.GetHead() != initial ||
		sprintSevenGit(t, path, "rev-parse", tracking) != pulled || status(ref).GetHead() != initial {
		t.Fatalf("Fetch returned %v and must only update the tracking ref.", fetched)
	}
	if replay := call(fetch); replay.GetOperationId() != fetched.GetOperationId() || replay.GetHead() != initial {
		t.Fatalf("The second fetch receipt changed the operation: %v.", replay)
	}
	pull := call(operate(ref, webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PULL))
	if pull.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED || pull.GetHead() != pulled || status(ref).GetHead() != pulled {
		t.Fatalf("The clean worktree did not fast-forward: %v.", pull)
	}

	published := botCommit(t, path, "from-worktree.txt", "Publish the worktree commit.")
	push := operate(ref, webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PUSH)
	first := call(push)
	var settled *webv1.OperateGitRemoteResponse
	waitFor(t, sprintSixWait, "the queued Git push to settle", func() bool {
		settled = call(push)
		return settled.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_PENDING
	})
	if settled.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED ||
		settled.GetOperationId() != first.GetOperationId() || settled.GetHead() != published ||
		sprintSevenGit(t, remote, "rev-parse", remoteBranch) != published {
		t.Fatalf("The push did not publish to the existing remote ref: %v.", settled)
	}
	if replay := call(push); replay.GetOperationId() != first.GetOperationId() || replay.GetHead() != published {
		t.Fatalf("The settled push receipt changed: %v.", replay)
	}
	f.github.mu.Lock()
	writes := f.github.gitPushes[s1RepoGitHubToken]
	f.github.mu.Unlock()
	if writes != 1 {
		t.Fatalf("The accepted push produced %d receive-pack writes.", writes)
	}

	sprintSevenGit(t, path, "branch", "--set-upstream-to=origin/main")
	protected := call(operate(ref, webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PUSH))
	if protected.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_PROTECTED ||
		sprintSevenGit(t, remote, "rev-parse", "refs/heads/main") != base {
		t.Fatalf("A worktree tried to push into the base branch: %v.", protected)
	}

	sprintSevenGit(t, path, "branch", "--set-upstream-to=origin/paired-topic")
	local := botCommit(t, path, "local-only.txt", "Advance the local branch.")
	sprintSevenGit(t, seed, "switch", "--detach", published)
	other := botCommit(t, seed, "remote-only.txt", "Advance the remote independently.")
	sprintSevenGit(t, seed, "push", remote, "HEAD:"+remoteBranch)
	diverged := call(operate(ref, webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PULL))
	if diverged.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_DIVERGED ||
		status(ref).GetHead() != local || sprintSevenGit(t, remote, "rev-parse", remoteBranch) != other {
		t.Fatalf("The divergent pull changed a branch: %v.", diverged)
	}

	main := &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: f.project(t,
		project, "project folder", func(p *webv1.Project) bool { return p.GetFolderId() != "" }).GetFolderId()}}
	mainStatus := status(main)
	refused := s1RepoKeyed(&webv1.OperateGitRemoteRequest{Checkout: main,
		Operation: webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH, ExpectedBranch: mainStatus.GetBranch(),
		ExpectedHead: mainStatus.GetHead(), Upstream: &webv1.GitUpstream{Remote: "origin", Ref: remoteBranch}})
	_, err := git.OperateGitRemote(t.Context(), refused)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || status(main).GetHead() != mainStatus.GetHead() {
		t.Fatalf("The main checkout was not refused safely: %v.", err)
	}
}
