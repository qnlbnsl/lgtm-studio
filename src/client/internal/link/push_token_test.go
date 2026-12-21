package link

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

type pushTokenPeer struct {
	fakeCallServer
	folderID string
	// cloneID is the clone_operation_id of the last request.
	cloneID string
	reply   *linkv1.GetPushTokenResponse
}

func (p *pushTokenPeer) GetPushToken(_ context.Context, req *connect.Request[linkv1.GetPushTokenRequest]) (*connect.Response[linkv1.GetPushTokenResponse], error) {
	p.folderID, p.cloneID = req.Msg.GetFolderId(), req.Msg.GetCloneOperationId()
	if err := p.record(req.Header().Get(linkTokenHeader)); err != nil {
		return nil, err
	}
	return connect.NewResponse(proto.CloneOf(p.reply)), nil
}

func TestGetPushTokenUsesTheCurrentStreamAndChecksExpiry(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	calls := NewCalls()
	fetcher, ok := any(calls).(interface {
		GetPushToken(context.Context, string) (*linkv1.GetPushTokenResponse, error)
	})
	if !ok {
		t.Fatal("The client cannot fetch a push token beside the stream.")
	}

	const token = "test-push-token"
	peer := &pushTokenPeer{reply: &linkv1.GetPushTokenResponse{
		Token: token, ExpiresAt: timestamppb.New(time.Now().Add(30 * time.Minute)),
		Identity: &linkv1.GitIdentity{Name: "Octo", Email: "Octo@users.noreply.github.com"},
	}}
	previous := newCallLinkClient
	newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) { return peer, nil, nil }
	t.Cleanup(func() { newCallLinkClient = previous })
	filter := NewOutgoingFilter()
	t.Cleanup(calls.bindRun(enroll.Server{}, sprint5ID(12), filter))
	calls.setToken("current-stream")
	folderID := sprint5ID(30)
	reply, err := fetcher.GetPushToken(t.Context(), folderID)
	if err != nil || !proto.Equal(reply, peer.reply) {
		t.Fatal("The client did not receive the expected push credentials.")
	}
	if got := peer.seen(); len(got) != 1 || got[0] != "current-stream" || peer.folderID != folderID {
		t.Fatal("The request did not name the folder and present the current stream's token.")
	}
	if !filter.ContainsSecret(token) {
		t.Fatal("The output filter did not learn the push token.")
	}
	peer.reply.ExpiresAt = timestamppb.New(time.Now().Add(-time.Minute))
	if _, err := fetcher.GetPushToken(t.Context(), folderID); !errors.Is(err, ErrCallRefused) {
		t.Error("The client accepted an expired token.")
	}
}
