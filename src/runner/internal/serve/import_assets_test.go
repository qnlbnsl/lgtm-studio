package serve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

// A record of 66 screens is longer than one message of the link, in both directions.
func TestLongImportAssetsTravelAsBytes(t *testing.T) {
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
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(worktree, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".lgtm/repository.md", "Start the sample product with make.\n")
	write("web/app.ts", "export const app = 1\n")
	mocks := &linkv1.RecordMocksRequest{}
	assets := &linkv1.CommitSetup{}
	for i := range 66 {
		screen := &linkv1.MockScreenRecord{Id: fmt.Sprintf("screen-%d", i), Name: fmt.Sprintf("Screen %d", i), Path: fmt.Sprintf("mockups/pages/screen-%d/index.html", i)}
		write(screen.Path, "<h1>Sample</h1>")
		assets.Screens = append(assets.Screens, screen.Path)
		for j := range 16 {
			state := &linkv1.MockStateRecord{Name: fmt.Sprintf("State %d", j), Path: fmt.Sprintf("mockups/pages/screen-%d/state-%d.html", i, j)}
			write(state.Path, "<h1>Sample</h1>")
			screen.States = append(screen.States, state)
			assets.AssetPaths = append(assets.AssetPaths, state.Path)
		}
		mocks.Screens = append(mocks.Screens, screen)
	}
	index, err := json.Marshal(map[string]any{"version": 1, "mockups": mocks})
	if err != nil {
		t.Fatal(err)
	}
	assets.AssetIndex = index
	if len(index) < 64<<10 {
		t.Fatalf("the index holds only %d bytes", len(index))
	}
	git("add", ".")
	git("-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "-q", "-m", "Record the screens")
	data, err := proto.Marshal(assets)
	if err != nil {
		t.Fatal(err)
	}

	setup := func(id string, size int) *linkv1.CallReply {
		stream.call(&linkv1.MachineCall{CallId: id, Changes: true, CheckoutPath: worktree, Kind: &linkv1.MachineCall_CommitSetup{CommitSetup: &linkv1.CommitSetup{
			Head: git("rev-parse", "HEAD"), Summary: "Imported.", ImportBranch: "lead", RequireGuide: true, AssetsSize: uint64(size),
			Identity: &linkv1.GitIdentity{Name: "O", Email: "o@example.com"}}}})
		go func() {
			for offset := 0; offset < len(data); offset += ChunkBytes {
				stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{CallId: id, Offset: uint64(offset), Data: data[offset:min(offset+ChunkBytes, len(data))]}}}
			}
			stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: id}}}
		}()
		for {
			if reply := stream.next(t).GetReply(); reply != nil {
				return reply
			}
		}
	}
	if reply := setup(callID(1), len(data)+1); reply.GetError() == nil {
		t.Fatal("accepted a setup whose bytes are incomplete", reply)
	}
	if reply := setup(callID(2), len(data)); reply.GetCommitSetup().GetCommit() == "" {
		t.Fatal(reply)
	}

	stream.call(&linkv1.MachineCall{CallId: callID(3), CheckoutPath: worktree, Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{}}})
	reply := stream.next(t)
	scan := reply.GetReply().GetRepositoryScan()
	if proto.Size(reply) > 64<<10 || len(scan.GetAssetIndex()) != 0 || scan.GetAssetIndexSize() == 0 || len(scan.GetScreens()) != 66 || len(scan.GetComponents()) == 0 || scan.GetPartial() {
		t.Fatalf("a scan of %d bytes: %.500v", proto.Size(reply), scan)
	}
	var got []byte
	for {
		frame := stream.next(t)
		if end := frame.GetEnd(); end != nil {
			if end.GetError() != nil {
				t.Fatal(end)
			}
			break
		}
		got = append(got, frame.GetBytes().GetData()...)
		stream.credit(callID(3), 1)
	}
	if uint64(len(got)) != scan.AssetIndexSize || !bytes.Equal(got, index) {
		t.Fatalf("received %d bytes, want the %d bytes of the index", len(got), len(index))
	}
}
