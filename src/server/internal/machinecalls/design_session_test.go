package machinecalls

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestDesignSessionFollowsReadyStream(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	hub := NewHub(Limits{Reply: 10 * time.Millisecond})
	stream := newFakeStream(ctx)
	go func() { _ = hub.Serve(ctx, "m1", stream) }()
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{DesignSession: true}}})
	if stream.next(t).GetReady() == nil || hub.WaitOnline(ctx, "m1") != nil || !hub.SupportsDesignSession("m1") || hub.SupportsDesignSession("m2") {
		t.Fatal("The ready stream did not advertise its design session.")
	}
	prepare := &linkv1.MachineCall{Kind: &linkv1.MachineCall_PrepareDesign{PrepareDesign: &linkv1.PrepareDesign{Tool: "create_page"}}}
	out := startCall(hub, ctx, "m1", Request{Call: prepare})
	sent := stream.next(t).GetCall()
	if sent.GetPrepareDesign().GetTool() != "create_page" {
		t.Fatalf("Expected preparation, got %v", sent)
	}
	// A normal call can expire while a large design is still being prepared.
	read := startCall(hub, ctx, "m1", Request{Call: readCall("file")})
	stream.next(t)
	wantCode(t, waitCall(t, read).err, connect.CodeDeadlineExceeded, sentenceNoAnswer)
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: sent.CallId, Result: &linkv1.CallReply_PrepareDesign{PrepareDesign: &linkv1.PreparedDesign{}},
	}}})
	if got := waitCall(t, out); got.err != nil || got.result.Reply.GetPrepareDesign() == nil {
		t.Fatalf("The preparation did not get its longer reply budget: %v", got.err)
	}
	serveStream(t, hub, "m1")
	if hub.WaitOnline(ctx, "m1") != nil || hub.SupportsDesignSession("m1") {
		t.Fatal("A new stream inherited an old capability.")
	}
	commit := &linkv1.MachineCall{Changes: true, Kind: &linkv1.MachineCall_CommitDesign{CommitDesign: &linkv1.CommitDesign{}}}
	discard := &linkv1.MachineCall{Kind: &linkv1.MachineCall_DiscardDesign{DiscardDesign: &linkv1.CommitDesign{}}}
	for _, call := range []*linkv1.MachineCall{prepare, commit, discard} {
		if _, err := hub.Call(ctx, "m1", Request{Call: call}); connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Fatalf("An unconfigured runner received %T: %v", call.Kind, err)
		}
	}
}
