package serve

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportSnapshotDiscovery(t *testing.T) {
	stream, root := start(t)
	architectureCheckout(t, root)
	const def = `{"suites":[{"key":"unit","kind":"go","go":{"packages":["."]}}]}`
	if err := os.MkdirAll(filepath.Join(root, ".lgtm"), 0755); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(root, ".lgtm", "tests.json")
	if err := os.WriteFile(settings, []byte(def), 0644); err != nil {
		t.Fatal(err)
	}
	architectureGit(t, root, "add", ".lgtm/tests.json")
	architectureGit(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "Commit tested settings")
	if err := os.WriteFile(settings, []byte("uncommitted"), 0644); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(def)))
	call := func(n int, timing web.ImportExtraChoice_Timing) *web.RepositoryInventory {
		t.Helper()
		extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "Root", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: timing}}}
		if timing == web.ImportExtraChoice_TIMING_NOW {
			extras.TestDefinitionSha256 = digest
			extras.Suites = []string{"unit"}
		}
		stream.call(&link.MachineCall{CallId: callID(n), CheckoutPath: root, Kind: &link.MachineCall_RepositoryScan{RepositoryScan: &link.RepositoryScan{ImportSnapshot: true, ImportSelection: extras}}})
		reply := stream.next(t).GetReply()
		if reply.GetError() != nil || proto.Size(reply) > 64<<10 {
			t.Fatal(reply.GetError())
		}
		return reply.GetRepositoryScan()
	}
	skipped := call(1, web.ImportExtraChoice_TIMING_SKIP)
	if skipped.GetTestDefinition() != def || len(skipped.GetDiscovery().GetSuites()) != 0 || skipped.GetDiscovery().GetTestDefinitionSha256() != digest {
		t.Fatal(skipped)
	}
	now := call(2, web.ImportExtraChoice_TIMING_NOW)
	got := now.GetDiscovery()
	if !slices.Equal(got.GetSuites(), []string{"unit"}) || !strings.Contains(got.GetGuide(), now.GetHead()) || strings.Contains(got.GetGuide(), architectureSecret) {
		t.Fatal(got)
	}
}
