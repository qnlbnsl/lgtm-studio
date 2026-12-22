package link

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/publish"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestPushCredentialsAllowLongTokensAndMachineCredentials(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	token := strings.Repeat("a", 8192)
	peer := &pushTokenPeer{reply: &linkv1.GetPushTokenResponse{
		Token: token, ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
		PushPath: linkv1.PushPath_PUSH_PATH_GIT,
		Identity: &linkv1.GitIdentity{Name: "Owner", Email: "9+owner@example.test"},
	}}
	previous := newCallLinkClient
	newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
		return peer, nil, nil
	}
	t.Cleanup(func() { newCallLinkClient = previous })
	calls := NewCalls()
	filter := NewOutgoingFilter()
	t.Cleanup(calls.bindRun(enroll.Server{}, sprint5ID(21), filter))
	calls.setToken("current-stream")
	folder := sprint5ID(25)
	if reply, err := calls.GetPushToken(t.Context(), folder); err != nil || len(reply.GetToken()) != len(token) {
		t.Fatal("The client refused an 8,192-byte credential.")
	}
	if !filter.ContainsSecret(token) || !filter.ContainsSecret(publish.BasicSecret(token)) {
		t.Fatal("The client did not register both spellings of the credential.")
	}
	peer.reply.Token += "b"
	if _, err := calls.GetPushToken(t.Context(), folder); !errors.Is(err, ErrCallRefused) {
		t.Fatal("The client accepted a credential larger than 8,192 bytes.")
	}
	peer.reply = &linkv1.GetPushTokenResponse{MachineCredentials: true, PushPath: linkv1.PushPath_PUSH_PATH_GIT}
	if reply, err := calls.GetPushToken(t.Context(), folder); err != nil || !reply.GetMachineCredentials() {
		t.Fatal("The client refused a credential-free machine push.")
	}
}
