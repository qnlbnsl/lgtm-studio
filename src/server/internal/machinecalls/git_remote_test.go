package machinecalls

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestGitRemoteCapabilityFencesMachineCalls(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	open := func(streamID string, supports bool) *fakeStream {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		stream := newFakeStream(ctx)
		go func() { _ = hub.ServeForLink(ctx, "m1", streamID, stream, nil) }()
		stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{GitRemote: supports}}})
		if stream.next(t).GetReady() == nil {
			t.Fatal("The service stream did not open.")
		}
		if err := hub.WaitOnline(ctx, "m1"); err != nil {
			t.Fatal(err)
		}
		return stream
	}
	call := func() Request {
		return Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_GitRemote{GitRemote: &linkv1.GitRemote{}}}}
	}
	open("older-link", false)
	if _, err := hub.Call(t.Context(), "m1", call()); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("An old client must not receive the call: %v.", err)
	}
	stream := open("current-link", true)
	if !hub.SupportsGitRemote("m1", "current-link") || hub.SupportsGitRemote("m1", "older-link") {
		t.Fatal("The capability must belong to the current authenticated link.")
	}
	out := startCall(hub, t.Context(), "m1", call())
	sent := stream.next(t).GetCall()
	if sent.GetGitRemote() == nil {
		t.Fatalf("The capable client did not receive the remote call: %v.", sent)
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: sent.GetCallId(), Result: &linkv1.CallReply_GitRemote{GitRemote: &linkv1.GitRemoteResult{
			State: linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED,
		}},
	}}})
	if result := waitCall(t, out); result.err != nil || result.result.Reply.GetGitRemote() == nil {
		t.Fatalf("The remote result did not return through the capable link: %v.", result)
	}
}
