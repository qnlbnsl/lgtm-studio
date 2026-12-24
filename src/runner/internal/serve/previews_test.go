package serve

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

// fakePreviews answers an exchange with a fixed response and keeps the request it received.
type fakePreviews struct {
	request  *linkv1.HttpExchange
	body     []byte
	response []byte
}

func (f *fakePreviews) Exchange(_ context.Context, request *linkv1.HttpExchange, body []byte) (*linkv1.HttpResponseHead, io.ReadCloser, *linkv1.CallError) {
	f.request, f.body = request, body
	if request.GetPreviewId() != "0190a1b2-c3d4-7e5f-8a9b-000000000001" {
		return nil, nil, &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "The preview is not running."}
	}
	head := &linkv1.HttpResponseHead{Status: 200, Headers: []*linkv1.HttpHeader{{Name: "Content-Type", Value: "text/html"}}}
	return head, io.NopCloser(bytes.NewReader(f.response)), nil
}

// startPreviews serves one stream with previews and a worktree of an agent.
func startPreviews(t *testing.T, previews Previews) (*fakeStream, string) {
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

	server := New(Options{Locator: checkout.Locator{Workspace: workspace}, Idle: 5 * time.Second, Previews: previews})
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
	if stream.next(t).GetOpen() == nil {
		t.Fatal("the first frame is not ServeOpen")
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	return stream, worktree
}

// G2, the runner's half on the stream: the request's body arrives as credited chunks up to the
// server's end, the reply heads the response, and its body follows as chunks with an end.
func TestHttpExchangeCarriesBodiesBothWays(t *testing.T) {
	t.Parallel()
	previews := &fakePreviews{response: bytes.Repeat([]byte("p"), 3*ChunkBytes+17)}
	stream, _ := startPreviews(t, previews)
	id := callID(1)
	stream.call(&linkv1.MachineCall{CallId: id, Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{
		PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Method: "POST", Target: "/form"}}})
	request := bytes.Repeat([]byte("r"), ChunkBytes+5)
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{CallId: id, Offset: 0, Data: request[:ChunkBytes]}}}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{CallId: id, Offset: ChunkBytes, Data: request[ChunkBytes:]}}}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: id}}}
	for range 2 {
		if credit := stream.next(t).GetCredit(); credit.GetCallId() != id || credit.GetChunks() != 1 {
			t.Fatalf("credit %v", credit)
		}
	}
	head := stream.next(t).GetReply().GetHttpExchange()
	if head.GetStatus() != 200 || len(head.GetHeaders()) != 1 {
		t.Fatalf("head %v", head)
	}
	var body []byte
	for {
		frame := stream.next(t)
		if end := frame.GetEnd(); end != nil {
			if end.GetError() != nil {
				t.Fatalf("end %v", end)
			}
			break
		}
		chunk := frame.GetBytes()
		if chunk.GetOffset() != uint64(len(body)) {
			t.Fatalf("chunk at %d after %d bytes", chunk.GetOffset(), len(body))
		}
		body = append(body, chunk.GetData()...)
	}
	if !bytes.Equal(body, previews.response) || !bytes.Equal(previews.body, request) || previews.request.GetTarget() != "/form" {
		t.Fatalf("response of %d bytes, request of %d bytes", len(body), len(previews.body))
	}

	// A request for a preview that does not run is refused before any byte of a response.
	other := callID(2)
	stream.call(&linkv1.MachineCall{CallId: other, Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{
		PreviewId: "0190a1b2-c3d4-7e5f-8a9b-0000000000ff", Method: "GET", Target: "/"}}})
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: other}}}
	if refusal := stream.next(t).GetReply().GetError(); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatalf("refusal %v", refusal)
	}
}

// A runner without previews answers an exchange unsupported, and StatMap reads the checkout's map.
func TestStatMapAndAnExchangeWithoutPreviews(t *testing.T) {
	t.Parallel()
	stream, worktree := startPreviews(t, nil)
	stream.call(&linkv1.MachineCall{CallId: callID(1), Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{
		PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Method: "GET", Target: "/"}}})
	if refusal := stream.next(t).GetReply().GetError(); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Fatalf("refusal %v", refusal)
	}
	if err := os.MkdirAll(filepath.Join(worktree, "floorplan"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "floorplan", "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	stream.call(&linkv1.MachineCall{CallId: callID(2), CheckoutPath: worktree, Kind: &linkv1.MachineCall_StatMap{StatMap: &linkv1.StatMap{}}})
	if stat := stream.next(t).GetReply().GetStatMap(); !stat.GetExists() || stat.GetSize() != 13 {
		t.Fatalf("stat %v", stat)
	}
}

// The runner reserves call capacity even if the server misses its own check.
func TestPreviewSocketAdmission(t *testing.T) {
	t.Parallel()
	stream := newFakeStream()
	s := &session{stream: stream, calls: make(map[string]*call)}
	for n := range commandrole.MaxPreviewSockets {
		s.calls[callID(n)] = &call{socket: true}
	}
	id := callID(commandrole.MaxPreviewSockets)
	s.start(&linkv1.MachineCall{CallId: id, Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{PreviewId: "preview", Websocket: true}}})
	reply := stream.next(t).GetReply()
	if reply.GetCallId() != id || reply.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY || s.calls[id] != nil {
		t.Fatal("runner admitted another socket at the machine limit")
	}
}

// Even a sender that ignores the viewer-side limits cannot exceed the byte
// budget. Only chunks written in order to the target earn more credit.
func TestPreviewSocketCreditAndLimits(t *testing.T) {
	t.Parallel()
	block := make([]byte, ChunkBytes)
	for _, test := range []struct {
		name   string
		chunks int
		last   *linkv1.CallBytes
	}{
		{"offset gap", 1, &linkv1.CallBytes{Offset: ChunkBytes + 1, Data: block}},
		{"oversized chunk", 0, &linkv1.CallBytes{Data: make([]byte, ChunkBytes+1)}},
		{"total budget", maxRequestBody / ChunkBytes, &linkv1.CallBytes{Offset: maxRequestBody, Data: block[:1]}},
	} {
		t.Run(test.name, func(t *testing.T) {
			stream := newFakeStream()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			c := &call{ctx: ctx, session: &session{stream: stream}, input: make(chan *linkv1.CallBytes, test.chunks+1)}
			for i := range test.chunks {
				c.input <- &linkv1.CallBytes{Offset: uint64(i * ChunkBytes), Data: block}
			}
			c.input <- test.last
			c.socketInput(io.Discard)
			if ctx.Err() != nil || len(stream.up) != test.chunks {
				t.Fatalf("credited %d chunks, want %d, context %v", len(stream.up), test.chunks, ctx.Err())
			}
			for range test.chunks {
				if credit := (<-stream.up).GetCredit(); credit.GetChunks() != 1 {
					t.Fatal("invalid credit")
				}
			}
		})
	}
}
