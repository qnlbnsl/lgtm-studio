package serve

import (
	"os/exec"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

func TestScanRefusesABranchWithoutItsBase(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = worktree, append(testgit.Env(), "HOME="+worktree)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	head := git("rev-parse", "HEAD")
	other := git("-c", "user.name=O", "-c", "user.email=o@example.com", "commit-tree", "-p", head, "-m", "Merged elsewhere", head+"^{tree}")
	for i, test := range []struct {
		commit  string
		refused bool
	}{{"", false}, {head, false}, {other, true}, {strings.Repeat("f", 40), true}, {"HEAD", true}} {
		stream.call(&linkv1.MachineCall{CallId: callID(i + 1), CheckoutPath: worktree, Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{ContainsCommit: test.commit}}})
		reply := stream.next(t).GetReply()
		if refused := reply.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED; refused != test.refused || !refused && reply.GetRepositoryScan() == nil {
			t.Fatal(test.commit, reply)
		}
	}
}
