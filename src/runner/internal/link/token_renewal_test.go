package link

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
)

// A machine that the owner approves on its live stream has no connection token until a later
// Welcome (issue 1643, item 8). When a call beside the stream waits for a token, the approved
// stream closes its request side after its queued results, and the client dials again at once
// without reporting a failure. The call then presents the token of the new stream.
func TestApprovalOnALiveStreamRenewsTheTokenForACall(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	for _, tc := range []struct {
		name string
		// callFirst starts the call while the stream still waits for approval.
		callFirst bool
	}{
		{name: "call after approval"},
		{name: "call before approval", callFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the shared newCallLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				fake := &fakeCallServer{}
				previous := newCallLinkClient
				newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) { return fake, nil, nil }
				t.Cleanup(func() { newCallLinkClient = previous })
				f.opts.Calls = NewCalls()
				cancel, done := f.start(t)
				defer cancel()

				first := f.next(t, 0)
				f.welcome(t, first, runWelcome(waitingApproval, 1, 0))
				if first.next(t).GetHeartbeat() == nil {
					t.Fatal("the waiting stream did not open with a heartbeat")
				}
				first.send(t, ackHeartbeat())

				type callResult struct {
					text string
					err  error
				}
				called := make(chan callResult, 1)
				startCall := func() {
					go func() {
						text, err := f.opts.Calls.GetStartInstructions(t.Context(), sprint5ID(20), sprint5ID(21))
						called <- callResult{text, err}
					}()
				}
				if tc.callFirst {
					startCall()
					requireEmpty(t, f.peer.opens, "a waiting stream ended for a token that approval has not granted")
					requireEmpty(t, first.closed, "a waiting stream ended while a call waited")
				}

				approval := stateCommand(5, time.Now().Add(time.Minute), 2, approvedApproval, "fixture machine")
				first.send(t, commandFrame(approval))
				var acked uint64
				// read takes the next frame of the first stream, answers heartbeats and events, and
				// says whether the client closed its request side.
				read := func() (result bool, closed bool) {
					frame := receiveWithin(t, first.read(), 5*time.Second, "the approved stream went quiet")
					switch {
					case frame.err != nil:
						return false, true
					case frame.frame.GetCommandResult() != nil:
						wantCommandResult(t, frame.frame.GetCommandResult(), approval, commandDone)
						return true, false
					case frame.frame.GetHeartbeat() != nil:
						first.send(t, ackHeartbeat())
					case frame.frame.GetEvent() != nil:
						if tc.callFirst {
							t.Fatal("the stream that ends for a token sent a fresh report; the next stream sends them")
						}
						acked = frame.frame.GetEvent().GetNumber()
						first.send(t, ackEvent(acked))
					default:
						t.Fatal("the approved stream sent an unexpected frame")
					}
					return false, false
				}
				sawResult := false
				for !sawResult {
					result, closed := read()
					if closed {
						t.Fatal("the approved stream closed before it sent the approval's result")
					}
					sawResult = result
				}
				if !tc.callFirst {
					for acked < 2 {
						if _, closed := read(); closed {
							t.Fatal("the approved stream closed while no call waited for a token")
						}
					}
					requireEmpty(t, f.peer.opens, "the approved stream was replaced while no call waited for a token")
					requireEmpty(t, first.closed, "the approved stream ended while no call waited for a token")
					startCall()
				}
				for {
					if _, closed := read(); closed {
						break
					}
				}
				requireEmpty(t, f.peer.opens, "the client dialled again before the server ended the old stream")
				first.refuse <- nil

				second := f.next(t, 0)
				f.welcome(t, second, runWelcome(approvedApproval, 2, acked))
				got := receiveNow(t, called, "the waiting call did not use the new stream's token")
				if got.err != nil || got.text != "You are a builder." {
					t.Fatalf("instructions %q, error %v", got.text, got.err)
				}
				if tokens := fake.seen(); len(tokens) != 1 || tokens[0] != fixtureToken {
					t.Fatalf("tokens presented %q, want only the new stream's", tokens)
				}
				for _, line := range f.diagnostics(t) {
					if line.Msg == "link_disconnected" || line.Msg == "link_refused" {
						t.Fatalf("the renewal of the token logged %q with code %q", line.Msg, line.Code)
					}
				}
				cancel()
				f.stop(t, done, nil)
			})
		})
	}
}
