package link

import (
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
)

// TestClonePushTokenNamesTheOperation checks the call of a clone, as the owner decided on
// 2026-12-07: the request names the clone's operation and no folder, a token needs no identity,
// and the output filter learns the token.
func TestClonePushTokenNamesTheOperation(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	const token = "ghu_cloneToken"
	peer := &pushTokenPeer{reply: &linkv1.GetPushTokenResponse{
		Token: token, ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)), Repository: "owner/repo",
	}}
	previous := newCallLinkClient
	newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) { return peer, nil, nil }
	t.Cleanup(func() { newCallLinkClient = previous })
	calls := NewCalls()
	filter := NewOutgoingFilter()
	t.Cleanup(calls.bindRun(enroll.Server{}, sprint5ID(41), filter))
	calls.setToken("current-stream")

	operation := "0190a0b0-0000-7000-8000-00000000c0de"
	reply, err := calls.GetClonePushToken(t.Context(), operation)
	if err != nil || reply.GetToken() != token {
		t.Fatalf("The clone's credentials were refused: %v", err)
	}
	if peer.cloneID != operation || peer.folderID != "" {
		t.Fatalf("The request named folder %q and clone %q.", peer.folderID, peer.cloneID)
	}
	if !filter.ContainsSecret(token) {
		t.Fatal("The output filter did not learn the clone's token.")
	}
	peer.reply = &linkv1.GetPushTokenResponse{MachineCredentials: true}
	if reply, err := calls.GetClonePushToken(t.Context(), operation); err != nil || !reply.GetMachineCredentials() {
		t.Fatalf("The client refused machine credentials for a clone: %v", err)
	}
	if _, err := calls.GetClonePushToken(t.Context(), "not-an-operation"); !errors.Is(err, ErrCallRefused) {
		t.Fatal("The client asked for a clone without a canonical operation.")
	}
}
