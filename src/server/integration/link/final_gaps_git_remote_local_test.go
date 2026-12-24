package linktest

import (
	"path/filepath"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// G6 also checks a configured remote that uses the machine's own Git credentials. The fixture
// can take over 20 seconds to prepare the server, runner and stand-in agent under load.
func TestFinalGapsG6GitRemoteConfiguredLocalFetch(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	lead, _, path := f.lead(t, "Read the configured remote.")
	ref := restAAgent(lead)
	status := f.status(t, ref)
	head, branch := status.GetHead(), status.GetBranch()
	remote := filepath.Join(t.TempDir(), "upstream.git")
	const upstream = "refs/heads/delivery"
	sprintSevenGit(t, f.checkout, "clone", "--bare", f.checkout, remote)
	sprintSevenGit(t, path, "remote", "add", "g6", remote)
	sprintSevenGit(t, path, "config", "branch."+branch+".remote", "g6")
	sprintSevenGit(t, path, "config", "branch."+branch+".merge", upstream)
	advance := s1RepoWriteCommit(t, f.checkout, "remote.txt", "The remote advanced.\n")
	sprintSevenGit(t, f.checkout, "push", remote, advance+":"+upstream)
	status = f.status(t, ref)
	if status.GetUpstream().GetRemote() != "g6" || status.GetUpstream().GetRef() != upstream {
		t.Fatalf("Status did not report the configured upstream: %v.", status)
	}
	result := restAChange(t, "fetch from the configured remote", f.git.OperateGitRemote, &webv1.OperateGitRemoteRequest{
		Checkout: ref, Operation: webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH,
		ExpectedBranch: branch, ExpectedHead: head, Upstream: status.GetUpstream(),
	})
	if result.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED || result.GetHead() != head ||
		sprintSevenGit(t, path, "rev-parse", "refs/remotes/g6/delivery") != advance {
		t.Fatalf("The configured remote fetch must update the tracking reference without moving the worktree: %v.", result)
	}
}
