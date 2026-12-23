package serve

import (
	"bytes"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

const architectureSecret = "never-in-a-scan-7f3a"

// architectureCheckout commits a small program into the worktree of the serve tests.
func architectureCheckout(t *testing.T, worktree string) {
	t.Helper()
	files := map[string]string{
		"go.mod":      "module example.com/demo\n\ngo 1.24\n",
		"main.go":     "// Command demo answers one web address.\npackage main\n\nimport \"net/http\"\n\nfunc main() {\n\thttp.HandleFunc(\"GET /api/things\", func(http.ResponseWriter, *http.Request) {})\n\t_ = http.ListenAndServe(\":8080\", nil)\n}\n",
		"schema.sql":  "CREATE TABLE things (id BIGINT PRIMARY KEY);\n",
		".env":        "TOKEN=" + architectureSecret + "\n",
		"README.md":   "# Demo\n",
		"web/app.ts":  "export async function things() {\n  return fetch('/api/things');\n}\n",
		"notes/a.txt": "A note.\n",
	}
	for name, content := range files {
		target := filepath.Join(worktree, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	architectureGit(t, worktree, append([]string{"add", "-f", "--"}, names...)...)
	architectureGit(t, worktree, "-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "-q", "-m", "A program")
}

func architectureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = testgit.Env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func architectureJob(n int) string {
	return "0190a1b2-c3d4-7e5f-8a9b-" + strings.Repeat("0", 11) + string(rune('0'+n))
}

// architectureAsk sends one action of the Architecture call and returns the first frame of the answer.
func architectureAsk(t *testing.T, stream *fakeStream, id, worktree string, action *linkv1.ArchitectureCall) *linkv1.CallReply {
	t.Helper()
	stream.call(&linkv1.MachineCall{CallId: id, CheckoutPath: worktree, Kind: &linkv1.MachineCall_Architecture{Architecture: action}})
	reply := stream.next(t).GetReply()
	if reply.GetCallId() != id {
		t.Fatalf("the reply is for the call %q, want %q: %v", reply.GetCallId(), id, reply)
	}
	return reply
}

// architectureRead reads one part of a result: the reply, the bytes and the end of the call.
func architectureRead(t *testing.T, stream *fakeStream, id, worktree, job string, offset, length uint64) (uint64, []byte) {
	t.Helper()
	reply := architectureAsk(t, stream, id, worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Read{Read: &linkv1.ArchitectureScanRead{JobId: job, Offset: offset, Length: length}}})
	part := reply.GetArchitecture().GetRead()
	if part == nil {
		t.Fatalf("the read answered %v", reply)
	}
	var data []byte
	for {
		frame := stream.next(t)
		if chunk := frame.GetBytes(); chunk != nil {
			if chunk.GetCallId() != id || chunk.GetOffset() != offset+uint64(len(data)) {
				t.Fatalf("a chunk of the call %q at %d, want the call %q at %d", chunk.GetCallId(), chunk.GetOffset(), id, offset+uint64(len(data)))
			}
			data = append(data, chunk.GetData()...)
			if len(data)%(8*ChunkBytes) == 0 {
				stream.credit(id, 8)
			}
			continue
		}
		end := frame.GetEnd()
		if end == nil || end.GetCallId() != id || end.GetError() != nil {
			t.Fatalf("the read ended with %v", frame)
		}
		return part.GetSize(), data
	}
}

func TestArchitectureCallMeasuresScansAndServesTheResult(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	opts := Options{Screen: func(text []byte) ([]byte, error) {
		return bytes.ReplaceAll(text, []byte("one web address"), []byte("[masked]")), nil
	}}
	opts.Locator.StateDir = state
	stream, worktree := startWithOptions(t, opts)
	architectureCheckout(t, worktree)
	before := architectureGit(t, worktree, "status", "--porcelain", "--ignored")

	// The probe counts the tracked files and reads none.
	probe := architectureAsk(t, stream, callID(1), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Probe{Probe: &linkv1.ArchitectureProbe{}}}).GetArchitecture().GetProbe()
	if probe.GetFiles() != 7 || probe.GetRevision() == "" || probe.GetBranch() != "lead" || probe.GetDirty() || probe.GetCompared() || len(probe.GetFingerprint()) != 64 {
		t.Fatalf("the probe answered %v", probe)
	}
	if _, err := os.Stat(filepath.Join(state, "architecture")); !os.IsNotExist(err) {
		t.Errorf("a probe wrote into the state folder: %v", err)
	}

	job := architectureJob(1)
	start := &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Start{Start: &linkv1.ArchitectureScanStart{JobId: job, UseCache: true}}}
	started := architectureAsk(t, stream, callID(2), worktree, start).GetArchitecture().GetStart()
	if started.GetJobId() != job || started.GetState() == linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNSPECIFIED {
		t.Fatalf("the start answered %v", started)
	}
	var done *linkv1.ArchitectureScanStatus
	for n := 0; ; n++ {
		done = architectureAsk(t, stream, callID(100+n), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Poll{Poll: &linkv1.ArchitectureScanPoll{JobId: job}}}).GetArchitecture().GetPoll()
		if done.GetState() != linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING {
			break
		}
		if n > 600 {
			t.Fatal("the scan did not end")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if done.GetState() != linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE || done.GetResultBytes() == 0 || len(done.GetResultSha256()) != sha256.Size || done.GetRevision() != probe.GetRevision() {
		t.Fatalf("the scan ended as %v", done)
	}
	// A second start of the same job starts nothing and answers the finished job.
	if again := architectureAsk(t, stream, callID(3), worktree, start).GetArchitecture().GetStart(); again.GetState() != linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE || !bytes.Equal(again.GetResultSha256(), done.GetResultSha256()) {
		t.Errorf("the second start answered %v", again)
	}

	size, packed := architectureRead(t, stream, callID(4), worktree, job, 0, 1<<20)
	if size != done.GetResultBytes() || uint64(len(packed)) != size {
		t.Fatalf("the read gave %d bytes of %d, and the status says %d", len(packed), size, done.GetResultBytes())
	}
	if sum := sha256.Sum256(packed); !bytes.Equal(sum[:], done.GetResultSha256()) {
		t.Error("the bytes of the result do not have the announced checksum")
	}
	if _, middle := architectureRead(t, stream, callID(5), worktree, job, 10, 20); !bytes.Equal(middle, packed[10:30]) {
		t.Error("a part from the middle is not the middle of the result")
	}
	scan, err := architecture.Unpack(packed)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.GetFiles()) != 7 || scan.GetRevision() != probe.GetRevision() || scan.GetFingerprint() != probe.GetFingerprint() {
		t.Errorf("the result has %d files, revision %q", len(scan.GetFiles()), scan.GetRevision())
	}
	var answered, called, table, private bool
	for _, endpoint := range scan.GetEndpoints() {
		answered = answered || endpoint.GetAddress() == "/api/things" && endpoint.GetPath() == "main.go"
	}
	for _, call := range scan.GetRemoteCalls() {
		// The analyzer of TypeScript is registered with the runner, so the website's call is found.
		called = called || call.GetPath() == "web/app.ts" && call.GetEndpointId() != ""
	}
	for _, store := range scan.GetStores() {
		table = table || store.GetId() == "table things"
	}
	for _, file := range scan.GetFiles() {
		if file.GetPath() == ".env" {
			private = file.GetSkipped() == "private" && file.GetLines() == 0
		}
		if file.GetPath() == "main.go" && file.GetDoc() != "Command demo answers [masked]." {
			t.Errorf("the sentence of main.go did not pass the outgoing filter: %q", file.GetDoc())
		}
	}
	if !answered || !called || !table || !private {
		t.Errorf("endpoint %v, call from the website %v, table %v, private file kept closed %v", answered, called, table, private)
	}
	unpacked, err := proto.Marshal(scan)
	if err != nil || bytes.Contains(unpacked, []byte(architectureSecret)) {
		t.Error("the result holds text of the environment file")
	}

	// The probe compares the checkout with the scan that the runner holds.
	compare := &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Probe{Probe: &linkv1.ArchitectureProbe{Fingerprint: scan.GetFingerprint()}}}
	if same := architectureAsk(t, stream, callID(6), worktree, compare).GetArchitecture().GetProbe(); !same.GetCompared() || same.GetChangedFiles() != 0 || same.GetFilesCached() == 0 {
		t.Errorf("the probe of the unchanged checkout answered %v", same)
	}
	// The scan and the probes left the checkout as it was.
	if after := architectureGit(t, worktree, "status", "--porcelain", "--ignored"); after != before {
		t.Errorf("the checkout changed:\n%s\nwas:\n%s", after, before)
	}
	if err := os.WriteFile(filepath.Join(worktree, "README.md"), []byte("# Demo\n\nChanged.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed := architectureAsk(t, stream, callID(7), worktree, compare).GetArchitecture().GetProbe(); !changed.GetCompared() || changed.GetChangedFiles() != 1 || len(changed.GetChangedPaths()) != 1 || changed.GetChangedPaths()[0] != "README.md" || !changed.GetDirty() {
		t.Errorf("the probe after an edit answered %v", changed)
	}

	// Refusals.
	large := architectureAsk(t, stream, callID(8), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Read{Read: &linkv1.ArchitectureScanRead{JobId: job, Length: 1<<20 + 1}}})
	if large.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE || large.GetError().GetDetail() != "The part is larger than 1 MiB." {
		t.Errorf("a read of more than 1 MiB answered %v", large)
	}
	bad := architectureAsk(t, stream, callID(9), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Poll{Poll: &linkv1.ArchitectureScanPoll{JobId: "../../x"}}})
	if bad.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER || bad.GetError().GetDetail() != "The call is not valid." {
		t.Errorf("a poll with a job that is no identifier answered %v", bad)
	}
	if empty := architectureAsk(t, stream, callID(10), worktree, &linkv1.ArchitectureCall{}); empty.GetError().GetDetail() != "The call is not valid." {
		t.Errorf("a call without an action answered %v", empty)
	}
	unknown := architectureAsk(t, stream, callID(11), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Poll{Poll: &linkv1.ArchitectureScanPoll{JobId: architectureJob(2)}}})
	if unknown.GetArchitecture().GetPoll().GetState() != linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN {
		t.Errorf("a poll of a job that never started answered %v", unknown)
	}
	missing := architectureAsk(t, stream, callID(12), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Read{Read: &linkv1.ArchitectureScanRead{JobId: architectureJob(2), Length: 10}}})
	if missing.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Errorf("a read of a job without a result answered %v", missing)
	}
	outside := architectureAsk(t, stream, callID(13), filepath.Dir(filepath.Dir(filepath.Dir(worktree))), &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Probe{Probe: &linkv1.ArchitectureProbe{}}})
	if outside.GetError() == nil {
		t.Errorf("a probe of a folder outside the workspace answered %v", outside)
	}

	// A cancel drops the result.
	cancelled := architectureAsk(t, stream, callID(14), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Cancel{Cancel: &linkv1.ArchitectureScanCancel{JobId: job}}}).GetArchitecture().GetCancel()
	if cancelled.GetState() != linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED || cancelled.GetResultBytes() != 0 {
		t.Errorf("the cancel answered %v", cancelled)
	}
	gone := architectureAsk(t, stream, callID(15), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Read{Read: &linkv1.ArchitectureScanRead{JobId: job, Length: 10}}})
	if gone.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Errorf("a read after the cancel answered %v", gone)
	}
}

func TestArchitectureCallWithoutAStateFolder(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	architectureCheckout(t, worktree)
	// A runner without a state folder still measures a checkout.
	probe := architectureAsk(t, stream, callID(1), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Probe{Probe: &linkv1.ArchitectureProbe{}}}).GetArchitecture().GetProbe()
	if probe.GetFiles() != 7 || probe.GetCompared() {
		t.Errorf("the probe answered %v", probe)
	}
	// It has nowhere to keep a result, so it refuses to scan.
	refused := architectureAsk(t, stream, callID(2), worktree, &linkv1.ArchitectureCall{Action: &linkv1.ArchitectureCall_Start{Start: &linkv1.ArchitectureScanStart{JobId: architectureJob(1)}}})
	if refused.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Errorf("a start without a state folder answered %v", refused)
	}
}

func TestNoScanStartsBeforeACall(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	opts := Options{}
	opts.Locator.StateDir = state
	stream, worktree := startWithOptions(t, opts)
	architectureCheckout(t, worktree)
	// Another call of the checkout runs no scan and makes no cache.
	stream.call(&linkv1.MachineCall{CallId: callID(1), CheckoutPath: worktree, Kind: &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{}}})
	if listed := stream.next(t).GetReply(); listed.GetListFolder() == nil {
		t.Fatalf("the listing answered %v", listed)
	}
	if _, err := os.Stat(filepath.Join(state, "architecture")); !os.IsNotExist(err) {
		t.Errorf("the runner made a cache for Architecture without an Architecture call: %v", err)
	}
}
