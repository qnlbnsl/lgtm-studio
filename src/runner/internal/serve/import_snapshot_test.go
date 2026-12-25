package serve

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
	"google.golang.org/protobuf/proto"
)

// The snapshot of an import names the files that can draw a screen. A repository with too many of them
// still gets its snapshot in one message, without the names.
func TestImportSnapshotFitsOneMessage(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	git := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env, cmd.Stdin = worktree, testgit.Env(), strings.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(string(out))
	}
	blob := git("export const n = 1;\n", "hash-object", "-w", "--stdin")
	for n, files := range []int{3, link.ServeMessageLimit / 4} {
		var tree strings.Builder
		for i := range files {
			fmt.Fprintf(&tree, "100644 blob %s\tView%05d.tsx\n", blob, i)
		}
		web := git(tree.String(), "mktree")
		root := git("040000 tree "+web+"\tweb\n", "mktree")
		head := git("", "-c", "user.name=O", "-c", "user.email=o@example.com", "commit-tree", root, "-p", "HEAD", "-m", "Views")
		git("", "update-ref", "HEAD", head)
		stream.call(&linkv1.MachineCall{CallId: callID(n), CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{ImportSnapshot: true}}})
		frame := stream.next(t)
		scan := frame.GetReply().GetRepositoryScan()
		if scan.GetHead() != head || proto.Size(frame) > link.ServeMessageLimit {
			t.Fatalf("The snapshot of %d files takes %d bytes: %v.", files, proto.Size(frame), frame.GetReply().GetError())
		}
		if (scan.ScreenSources != nil) != (files == 3) {
			t.Errorf("The snapshot of %d files has %d bytes of screen files.", files, len(scan.ScreenSources))
		}
	}
}
