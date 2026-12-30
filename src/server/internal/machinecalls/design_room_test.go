package machinecalls

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestDesignRoomSlowPage(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	ctx := t.Context()
	_, _, stop := serveStream(t, hub, "runner")
	defer stop()
	request := &link.MachineCall{Kind: &link.MachineCall_JoinDesignRoom{JoinDesignRoom: &link.JoinDesignRoom{Path: "drawing.fig"}}}
	if _, _, err := hub.Open(ctx, "runner", request); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatal("Joined without the capability.", err)
	}
	stream := newFakeStream(ctx)
	go func() { _ = hub.Serve(ctx, "runner", stream) }()
	stream.send(&link.ServeRequest{Up: &link.ServeRequest_Open{Open: &link.ServeOpen{DesignRoom: true}}})
	if stream.next(t).GetReady() == nil || hub.WaitOnline(ctx, "runner") != nil {
		t.Fatal("Runner unavailable.")
	}
	var call *Long
	var err error
	opened := make(chan struct{})
	go func() { call, _, err = hub.Open(ctx, "runner", request); close(opened) }()
	id := stream.next(t).GetCall().GetCallId()
	stream.send(&link.ServeRequest{Up: &link.ServeRequest_Reply{Reply: &link.CallReply{CallId: id, Result: &link.CallReply_JoinDesignRoom{JoinDesignRoom: &link.DesignRoomJoined{}}}}})
	<-opened
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	// The page takes no bytes. No credit is returned, and a runner
	// exceeding the bounded queue loses only this call.
	for i := 0; i < creditWindow+2; i++ {
		stream.send(&link.ServeRequest{Up: &link.ServeRequest_Bytes{Bytes: &link.CallBytes{CallId: id, Offset: uint64(i), Data: []byte{1}}}})
	}
	select {
	case <-call.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("An overrun blocked the service stream.")
	}
	call.Close()
	if stream.next(t).GetEnd().GetCallId() != id || !hub.Online("runner") {
		t.Fatal("A stalled join returned credit or lost the machine.")
	}
}
