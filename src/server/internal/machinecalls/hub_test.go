package machinecalls

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
)

// fakeStream is the machine's end of one service stream, held in memory.
type fakeStream struct {
	ctx  context.Context
	up   chan *linkv1.ServeRequest
	down chan *linkv1.ServeResponse
}

func newFakeStream(ctx context.Context) *fakeStream {
	return &fakeStream{ctx: ctx, up: make(chan *linkv1.ServeRequest, 128), down: make(chan *linkv1.ServeResponse, 256)}
}

func (f *fakeStream) Receive() (*linkv1.ServeRequest, error) {
	select {
	case msg, ok := <-f.up:
		if !ok {
			return nil, io.EOF
		}
		return msg, nil
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	}
}

func (f *fakeStream) Send(msg *linkv1.ServeResponse) error {
	select {
	case f.down <- msg:
		return nil
	case <-f.ctx.Done():
		return f.ctx.Err()
	}
}

// next returns the server's next frame to the machine.
func (f *fakeStream) next(t *testing.T) *linkv1.ServeResponse {
	t.Helper()
	select {
	case msg := <-f.down:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("The server sent no frame on the service stream.")
		return nil
	}
}

// quiet checks that the server sends nothing for a while.
func (f *fakeStream) quiet(t *testing.T, what string) {
	t.Helper()
	select {
	case msg := <-f.down:
		t.Fatalf("%s, but the server sent %v.", what, msg)
	case <-time.After(150 * time.Millisecond):
	}
}

func (f *fakeStream) send(frame *linkv1.ServeRequest) { f.up <- frame }

// serveStream opens a service stream of the machine and waits for ServeReady.
func serveStream(t *testing.T, hub *Hub, machineID string) (*fakeStream, <-chan error, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stream := newFakeStream(ctx)
	done := make(chan error, 1)
	go func() { done <- hub.Serve(ctx, machineID, stream) }()
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}})
	if stream.next(t).GetReady() == nil {
		t.Fatal("The server did not answer ServeOpen with ServeReady.")
	}
	return stream, done, cancel
}

type callOutcome struct {
	result Result
	err    error
}

func startCall(hub *Hub, ctx context.Context, machineID string, req Request) <-chan callOutcome {
	out := make(chan callOutcome, 1)
	go func() {
		result, err := hub.Call(ctx, machineID, req)
		out <- callOutcome{result, err}
	}()
	return out
}

func waitCall(t *testing.T, out <-chan callOutcome) callOutcome {
	t.Helper()
	select {
	case got := <-out:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("The call did not end.")
		return callOutcome{}
	}
}

func wantCode(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || ce.Message() != sentence {
		t.Fatalf("The call ended with %v, want %v with %q.", err, code, sentence)
	}
}

func readCall(path string) *linkv1.MachineCall {
	return &linkv1.MachineCall{Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: path, Length: 1 << 20}}}
}

// A read gets its reply first, then its bytes. The machine may send 8 chunks before the server
// credits any, and the server credits what it received, so a file of 10 chunks arrives whole.
func TestCallReadsBytesWithCredit(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	stream, _, _ := serveStream(t, hub, "m1")
	out := startCall(hub, t.Context(), "m1", Request{Call: readCall("a.txt"), Download: 1 << 20})

	call := stream.next(t).GetCall()
	if call == nil || call.GetReadFile().GetPath() != "a.txt" || len(call.GetCallId()) != 36 {
		t.Fatalf("The machine received %v, want the read with a call identifier.", call)
	}
	id := call.GetCallId()
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: id, Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: 10 * ChunkBytes}}}}})
	var want []byte
	chunk := func(n int) {
		data := bytes.Repeat([]byte{byte('a' + n)}, ChunkBytes)
		want = append(want, data...)
		stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Bytes{Bytes: &linkv1.CallBytes{
			CallId: id, Offset: uint64(n * ChunkBytes), Data: data}}})
	}
	for n := range 8 {
		chunk(n)
	}
	var credited uint32
	for credited < 2 {
		credit := stream.next(t).GetCredit()
		if credit == nil || credit.GetCallId() != id {
			t.Fatal("The server did not credit the chunks it received.")
		}
		credited += credit.GetChunks()
	}
	chunk(8)
	chunk(9)
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: id}}})

	got := waitCall(t, out)
	if got.err != nil {
		t.Fatalf("The read failed: %v", got.err)
	}
	if got.result.Reply.GetReadFile().GetSize() != 10*ChunkBytes || !bytes.Equal(got.result.Data, want) {
		t.Fatal("The read did not return its reply and every byte in order.")
	}
}

// A write sends at most 8 chunks before the machine credits more, then its end, and the machine
// replies after the last byte.
func TestCallWritesBytesOnlyWithCredit(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	stream, _, _ := serveStream(t, hub, "m1")
	upload := bytes.Repeat([]byte("x"), 10*ChunkBytes)
	out := startCall(hub, t.Context(), "m1", Request{Call: &linkv1.MachineCall{Changes: true,
		Kind: &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{Path: "a.txt", Size: uint64(len(upload))}}},
		Upload: upload})

	id := stream.next(t).GetCall().GetCallId()
	var got []byte
	for range 8 {
		piece := stream.next(t).GetBytes()
		if piece == nil || piece.GetCallId() != id || piece.GetOffset() != uint64(len(got)) {
			t.Fatal("The server did not send the write's first chunks in order.")
		}
		got = append(got, piece.GetData()...)
	}
	stream.quiet(t, "The server had 8 chunks without credit")
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: id, Chunks: 8}}})
	for range 2 {
		got = append(got, stream.next(t).GetBytes().GetData()...)
	}
	if end := stream.next(t).GetEnd(); end == nil || end.GetCallId() != id || end.GetError() != nil {
		t.Fatal("The server did not end the write after its last byte.")
	}
	if !bytes.Equal(got, upload) {
		t.Fatal("The machine did not receive every byte of the write.")
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: id, Result: &linkv1.CallReply_WriteFile{WriteFile: &linkv1.WriteFileReply{Sha256: make([]byte, 32)}}}}})
	if result := waitCall(t, out); result.err != nil || result.result.Reply.GetWriteFile() == nil {
		t.Fatalf("The write did not return the machine's reply: %v", result.err)
	}
}

// A machine has at most one service stream. A newer one ends the older one with `aborted`, and a
// call that the older one carried fails with "The machine is not connected."
func TestNewerStreamEndsOlder(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	older, olderDone, _ := serveStream(t, hub, "m1")
	out := startCall(hub, t.Context(), "m1", Request{Call: readCall("a.txt"), Download: 1 << 20})
	older.next(t)

	newer, _, _ := serveStream(t, hub, "m1")
	select {
	case err := <-olderDone:
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeAborted {
			t.Fatalf("The older stream ended with %v, want aborted.", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("The older stream did not end.")
	}
	wantCode(t, waitCall(t, out).err, connect.CodeUnavailable, "The machine is not connected.")

	// The newer stream carries the next call.
	next := startCall(hub, t.Context(), "m1", Request{Call: readCall("b.txt")})
	if newer.next(t).GetCall().GetReadFile().GetPath() != "b.txt" {
		t.Fatal("The newer stream did not carry the next call.")
	}
	_ = next
}

// A lost stream fails its calls, and a machine without a stream refuses a call at once.
func TestLostStreamFailsCalls(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	wantCode(t, waitCall(t, startCall(hub, t.Context(), "m1", Request{Call: readCall("a.txt")})).err,
		connect.CodeUnavailable, "The machine is not connected.")

	stream, done, cancel := serveStream(t, hub, "m1")
	out := startCall(hub, t.Context(), "m1", Request{Call: readCall("a.txt")})
	stream.next(t)
	if !hub.Online("m1") {
		t.Fatal("The machine with a service stream is not online.")
	}
	cancel()
	<-done
	wantCode(t, waitCall(t, out).err, connect.CodeUnavailable, "The machine is not connected.")
	if hub.Online("m1") {
		t.Fatal("The machine is still online after its stream ended.")
	}
}

// A call without a reply fails after the reply limit with "The machine did not answer in time."
func TestCallWithoutReplyTimesOut(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{Reply: 100 * time.Millisecond})
	stream, _, _ := serveStream(t, hub, "m1")
	out := startCall(hub, t.Context(), "m1", Request{Call: readCall("a.txt")})
	stream.next(t)
	wantCode(t, waitCall(t, out).err, connect.CodeDeadlineExceeded, "The machine did not answer in time.")
}

// A machine has at most 64 open calls. The 65th is refused with "The machine is busy."
func TestSixtyFifthCallIsRefused(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	stream, _, _ := serveStream(t, hub, "m1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range 64 {
		startCall(hub, ctx, "m1", Request{Call: readCall("a.txt")})
	}
	for range 64 {
		if stream.next(t).GetCall() == nil {
			t.Fatal("The machine did not receive the 64 open calls.")
		}
	}
	wantCode(t, waitCall(t, startCall(hub, t.Context(), "m1", Request{Call: readCall("a.txt")})).err,
		connect.CodeResourceExhausted, "The machine is busy.")
}

func TestChatPromotionWaitsPastOrdinaryReplyLimit(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{Reply: 10 * time.Millisecond})
	stream, _, _ := serveStream(t, hub, "m1")
	call := &linkv1.MachineCall{Changes: true, Kind: &linkv1.MachineCall_StageChatPromotion{
		StageChatPromotion: &linkv1.StageChatPromotion{},
	}}
	out := startCall(hub, t.Context(), "m1", Request{Call: call})
	id := stream.next(t).GetCall().GetCallId()
	// Two ordinary calls can time out while this checkout is still running.
	for range 2 {
		read := startCall(hub, t.Context(), "m1", Request{Call: readCall("file")})
		stream.next(t)
		wantCode(t, waitCall(t, read).err, connect.CodeDeadlineExceeded, sentenceNoAnswer)
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: id, Result: &linkv1.CallReply_StageChatPromotion{StageChatPromotion: &linkv1.StageChatPromotionReply{}},
	}}})
	if got := waitCall(t, out); got.err != nil || got.result.Reply.GetStageChatPromotion() == nil {
		t.Fatalf("The promotion did not get its longer reply budget: %v", got.err)
	}
}

// A busy machine can need up to 40 seconds to capture or compare an interface.
func TestCaptureWaitsPastOrdinaryReplyLimit(t *testing.T) {
	t.Parallel()
	for name, exchange := range map[string]*linkv1.HttpExchange{
		"capture": {PreviewId: "p", Capture: &linkv1.UiPageScript{}},
		"compare": {CompareUi: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			hub := NewHub(Limits{Reply: 10 * time.Millisecond})
			stream, _, _ := serveStream(t, hub, "m1")
			out := startCall(hub, t.Context(), "m1", Request{Call: &linkv1.MachineCall{
				Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: exchange},
			}})
			id := stream.next(t).GetCall().GetCallId()
			read := startCall(hub, t.Context(), "m1", Request{Call: readCall("file")})
			stream.next(t)
			wantCode(t, waitCall(t, read).err, connect.CodeDeadlineExceeded, sentenceNoAnswer)
			stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
				CallId: id, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Detail: "The capture ran out of time."}},
			}}})
			if got := waitCall(t, out); got.err != nil || got.result.Reply.GetError() == nil {
				t.Fatalf("The runner's own answer did not arrive: %v", got.err)
			}
		})
	}
}

// A long record travels as bytes in both directions, and a short one in its message.
func TestImportAssetsTravelAsBytes(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	stream, _, _ := serveStream(t, hub, "m1")
	short, err := SetupRequest(&linkv1.CommitSetup{Head: "h", Screens: []string{"home.html"}})
	if err != nil || short.Upload != nil || len(short.Call.GetCommitSetup().Screens) != 1 {
		t.Fatal(short, err)
	}
	index := bytes.Repeat([]byte("i"), importlimits.InlineBytes+1)
	setup := &linkv1.CommitSetup{Head: "h", Screens: []string{"home.html"}, AssetPaths: []string{"home.html", "error.html"}, AssetIndex: index}
	long, err := SetupRequest(setup)
	if err != nil {
		t.Fatal(err)
	}
	out := startCall(hub, t.Context(), "m1", long)
	call := stream.next(t).GetCall()
	sent := call.GetCommitSetup()
	if sent.GetHead() != "h" || len(sent.Screens)+len(sent.AssetPaths)+len(sent.AssetIndex) != 0 {
		t.Fatal(sent)
	}
	var data []byte
	for uint64(len(data)) < sent.AssetsSize {
		data = append(data, stream.next(t).GetBytes().GetData()...)
	}
	assets := new(linkv1.CommitSetup)
	if err := proto.Unmarshal(data, assets); err != nil || stream.next(t).GetEnd() == nil || !proto.Equal(assets, &linkv1.CommitSetup{Screens: setup.Screens, AssetPaths: setup.AssetPaths, AssetIndex: index}) {
		t.Fatal("lost a part of the setup", err)
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: call.CallId, Result: &linkv1.CallReply_CommitSetup{CommitSetup: &linkv1.GitCommitReply{}}}}})
	if got := waitCall(t, out); got.err != nil {
		t.Fatal(got.err)
	}

	for _, size := range []int{len(index), len(index) + 1} {
		out = startCall(hub, t.Context(), "m1", Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{}}}})
		id := stream.next(t).GetCall().GetCallId()
		stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_RepositoryScan{
			RepositoryScan: &webv1.RepositoryInventory{Head: "h", AssetIndexSize: uint64(size)}}}}})
		for offset := 0; offset < len(index); offset += ChunkBytes {
			stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Bytes{Bytes: &linkv1.CallBytes{CallId: id, Offset: uint64(offset), Data: index[offset:min(offset+ChunkBytes, len(index))]}}})
		}
		stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: id}}})
		got := waitCall(t, out)
		if size > len(index) {
			if got.err == nil {
				t.Fatal("accepted an incomplete index")
			}
			continue
		}
		if scan := got.result.Reply.GetRepositoryScan(); got.err != nil || !bytes.Equal(scan.GetAssetIndex(), index) || scan.AssetIndexSize != 0 || got.result.Data != nil {
			t.Fatal(got.err)
		}
	}
}
