package serve

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

// fakeStream is the server's end of a service stream in memory.
type fakeStream struct {
	up     chan *linkv1.ServeRequest
	down   chan *linkv1.ServeResponse
	closed chan struct{}
	once   sync.Once
}

func newFakeStream() *fakeStream {
	return &fakeStream{up: make(chan *linkv1.ServeRequest, 4096), down: make(chan *linkv1.ServeResponse, 256), closed: make(chan struct{})}
}

func (f *fakeStream) Send(frame *linkv1.ServeRequest) error {
	select {
	case <-f.closed:
		return io.EOF
	case f.up <- frame:
		return nil
	}
}

func (f *fakeStream) Receive() (*linkv1.ServeResponse, error) {
	select {
	case <-f.closed:
		return nil, io.EOF
	case frame := <-f.down:
		return frame, nil
	}
}

func (f *fakeStream) Roles() (bool, bool)  { return true, true }
func (f *fakeStream) CloseRequest() error  { f.once.Do(func() { close(f.closed) }); return nil }
func (f *fakeStream) CloseResponse() error { return f.CloseRequest() }

func (f *fakeStream) next(t *testing.T) *linkv1.ServeRequest {
	t.Helper()
	select {
	case frame := <-f.up:
		return frame
	case <-time.After(10 * time.Second):
		t.Fatal("no frame from the runner")
		return nil
	}
}

func (f *fakeStream) quiet(t *testing.T) {
	t.Helper()
	select {
	case frame := <-f.up:
		t.Fatalf("the runner sent %v", frame)
	case <-time.After(200 * time.Millisecond):
	}
}

func (f *fakeStream) call(machineCall *linkv1.MachineCall) {
	f.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Call{Call: machineCall}}
}

func (f *fakeStream) credit(id string, chunks uint32) {
	f.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Credit{Credit: &linkv1.CallCredit{CallId: id, Chunks: chunks}}}
}

func callID(n int) string { return fmt.Sprintf("0190a1b2-c3d4-7e5f-8a9b-%012x", n) }

// start makes a worktree of an agent in a workspace, serves one stream, and opens it.
func start(t *testing.T) (*fakeStream, string) {
	return startWithOptions(t, Options{})
}

func startWithOptions(t *testing.T, opts Options) (*fakeStream, string) {
	return startConfigured(t, opts, nil)
}

func startConfigured(t *testing.T, opts Options, configure func(*Options)) (*fakeStream, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(base, "workspace")
	main := filepath.Join(workspace, "repo")
	worktree := filepath.Join(workspace, "worktrees", "agent")
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(testgit.Env(), "HOME="+base)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	git(main, "init", "-q", "-b", "main")
	git(main, "-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "-q", "--allow-empty", "-m", "first")
	git(main, "worktree", "add", "-q", "-b", "lead", worktree)
	if err := os.WriteFile(filepath.Join(worktree, "big.txt"), []byte(strings.Repeat("x", 300<<10)), 0o644); err != nil {
		t.Fatal(err)
	}

	opts.Locator.Workspace = workspace
	opts.Idle = 5 * time.Second
	if configure != nil {
		configure(&opts)
	}
	server := New(opts)
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(ctx, stream)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	open := stream.next(t).GetOpen()
	if open == nil || open.DesignRoom != (opts.Designs != nil) || open.DesignSession != (opts.Designs != nil) {
		t.Fatalf("unexpected ServeOpen %v", open)
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	return stream, worktree
}

// The runner sends at most 8 chunks of a call that the server has not credited.
func TestBytesWaitForCredit(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	id := callID(1)
	stream.call(&linkv1.MachineCall{CallId: id, CheckoutPath: worktree,
		Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: "big.txt", Length: 1 << 20}}})
	if info := stream.next(t).GetReply().GetReadFile(); info.GetSize() != 300<<10 || info.GetKind() != linkv1.FileKind_FILE_KIND_TEXT {
		t.Fatalf("reply %v", info)
	}
	var received uint64
	for range 8 {
		chunk := stream.next(t).GetBytes()
		if chunk.GetOffset() != received || len(chunk.GetData()) != ChunkBytes {
			t.Fatalf("chunk at %d of %d bytes", chunk.GetOffset(), len(chunk.GetData()))
		}
		received += uint64(len(chunk.GetData()))
	}
	stream.quiet(t)
	stream.credit(id, 2)
	for range 2 {
		received += uint64(len(stream.next(t).GetBytes().GetData()))
	}
	if end := stream.next(t).GetEnd(); end == nil || end.GetError() != nil || received != 300<<10 {
		t.Fatalf("end %v after %d bytes", end, received)
	}
}

// A repeated changing call gets its first reply and runs nothing, and a save takes the server's
// bytes with credit.
func TestChangingCallsKeepReceipts(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	create := func(id string) *linkv1.CallReply {
		stream.call(&linkv1.MachineCall{CallId: id, Changes: true, CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_CreateEntry{CreateEntry: &linkv1.CreateEntry{Path: "new.txt", Kind: linkv1.EntryKind_ENTRY_KIND_FILE}}})
		return stream.next(t).GetReply()
	}
	if first := create(callID(1)); first.GetCreateEntry() == nil {
		t.Fatalf("first creation %v", first)
	}
	if repeat := create(callID(1)); repeat.GetCreateEntry() == nil {
		t.Fatalf("the repeat ran again: %v", repeat)
	}
	if other := create(callID(2)); other.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS {
		t.Fatalf("a new call on the same path: %v", other)
	}

	text := []byte(strings.Repeat("y", 40000))
	stream.call(&linkv1.MachineCall{CallId: callID(3), Changes: true, CheckoutPath: worktree,
		Kind: &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{Path: "new.txt", BaseSha256: sha(nil), Size: uint64(len(text))}}})
	for offset := 0; offset < len(text); offset += ChunkBytes {
		data := text[offset:min(offset+ChunkBytes, len(text))]
		stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{CallId: callID(3), Offset: uint64(offset), Data: data}}}
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: callID(3)}}}
	credits := 0
	for {
		frame := stream.next(t)
		if frame.GetCredit() != nil {
			credits += int(frame.GetCredit().GetChunks())
			continue
		}
		if string(frame.GetReply().GetWriteFile().GetSha256()) != string(sha(text)) {
			t.Fatalf("save reply %v", frame)
		}
		break
	}
	if credits != 2 {
		t.Errorf("the runner credited %d chunks, want 2", credits)
	}
	if saved, _ := os.ReadFile(filepath.Join(worktree, "new.txt")); string(saved) != string(text) {
		t.Error("the file does not hold the saved text")
	}
}

func sha(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

// A8: a machine has at most 64 open calls, and another is refused as busy.
func TestSixtyFifthCallIsBusy(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	for n := range 64 {
		stream.call(&linkv1.MachineCall{CallId: callID(n), CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: "big.txt", Length: 1 << 20}}})
	}
	// Each read holds after its reply and 8 chunks, waiting for credit.
	for range 64 * 9 {
		stream.next(t)
	}
	stream.call(&linkv1.MachineCall{CallId: callID(64), CheckoutPath: worktree,
		Kind: &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{}}})
	refusal := stream.next(t).GetReply()
	if refusal.GetCallId() != callID(64) || refusal.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY ||
		refusal.GetError().GetDetail() != "The machine is busy." {
		t.Fatalf("the 65th call got %v", refusal)
	}
}

// A text file passes the outgoing filter, and a picture is shown as it is.
func TestTextIsScreenedAndPicturesAreNot(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(base, "workspace", "worktrees", "agent")
	main := filepath.Join(base, "workspace", "repo")
	for _, args := range [][]string{{"init", "-q", "-b", "main", main}, {"-C", main, "-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "-q", "--allow-empty", "-m", "first"},
		{"-C", main, "worktree", "add", "-q", "-b", "lead", worktree}} {
		git := exec.Command("git", args...)
		git.Env = testgit.Env()
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	png := append([]byte("\x89PNG\r\n\x1a\nTOKEN-1234"), make([]byte, 32)...)
	if err := os.WriteFile(filepath.Join(worktree, "a.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "a.txt"), []byte("key TOKEN-1234\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := New(Options{Locator: checkout.Locator{Workspace: filepath.Join(base, "workspace")},
		Screen: func(text []byte) ([]byte, error) {
			return []byte(strings.ReplaceAll(string(text), "TOKEN-1234", "[redacted]")), nil
		}})
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = server.Serve(ctx, stream) }()
	stream.next(t)
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	read := func(n int, path string) []byte {
		stream.call(&linkv1.MachineCall{CallId: callID(n), CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: path, Length: 1 << 20}}})
		stream.next(t)
		data := stream.next(t).GetBytes().GetData()
		stream.next(t)
		return data
	}
	if text := read(1, "a.txt"); string(text) != "key [redacted]\n" {
		t.Errorf("text %q", text)
	}
	if picture := read(2, "a.png"); string(picture) != string(png) {
		t.Error("the picture was changed")
	}
}

func TestUnsupportedPromotionSkipsCheckout(t *testing.T) {
	t.Parallel()
	server := New(Options{})
	reply := server.change(t.Context(), &linkv1.MachineCall{
		CallId: callID(1), Changes: true, CheckoutPath: "",
		Kind: &linkv1.MachineCall_StageChatPromotion{StageChatPromotion: &linkv1.StageChatPromotion{}},
	}, nil)
	if reply.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Fatal("tried to resolve a checkout without promotion support", reply)
	}
}

func TestPromotionStageIsAChangingRepositoryCall(t *testing.T) {
	t.Parallel()
	var called int
	stream, worktree := startWithOptions(t, Options{StageChatPromotion: func(_ context.Context, state, workspace, path string, stage *linkv1.StageChatPromotion) (*linkv1.StageChatPromotionReply, *linkv1.CallError) {
		called++
		if path != filepath.Join(workspace, "repo") || stage.SourceAgentId != "chat" {
			t.Error("wrong staging checkout or agent")
		}
		return &linkv1.StageChatPromotionReply{SessionReady: true}, nil
	}})
	source := filepath.Join(filepath.Dir(filepath.Dir(worktree)), "repo")
	stage := func(id int, path string, changes bool) *linkv1.CallReply {
		stream.call(&linkv1.MachineCall{CallId: callID(id), Changes: changes, CheckoutPath: path, Kind: &linkv1.MachineCall_StageChatPromotion{
			StageChatPromotion: &linkv1.StageChatPromotion{SourceAgentId: "chat"},
		}})
		return stream.next(t).GetReply()
	}
	if stage(1, worktree, true).GetError() == nil || stage(2, source, false).GetError() == nil {
		t.Fatal("accepted a wrong scope or missing change flag")
	}
	for range 2 {
		if !stage(3, source, true).GetStageChatPromotion().GetSessionReady() {
			t.Fatal("missing staged session")
		}
	}
	if called != 1 {
		t.Fatalf("staged %d times", called)
	}
}
