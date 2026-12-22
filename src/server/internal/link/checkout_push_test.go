package link

import (
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCheckoutPushResultBindsAcceptedHead(t *testing.T) {
	t.Parallel()
	accepted := strings.Repeat("a", 40)
	remote := strings.Repeat("c", 40)
	cmd := &linkv1.Command{Action: &linkv1.Command_PushCheckout{PushCheckout: &linkv1.PushCheckout{
		Spec: &linkv1.GitRemoteSpec{ExpectedHead: accepted},
	}}}
	payload, err := proto.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	push := &linkv1.PushBranchResult{LocalCommit: strings.Repeat("b", 40), RemoteCommit: remote,
		GitRemote: &linkv1.GitRemoteResult{State: linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED, Head: &remote}}
	if _, err := encodeCheckoutPush(payload, push, OutcomeDone); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("The success must identify the accepted source head: %v.", err)
	}
	push.LocalCommit = accepted
	wire, err := encodeCheckoutPush(payload, push, OutcomeDone)
	got := new(linkv1.PushBranchResult)
	if err != nil || proto.Unmarshal(wire, got) != nil || !proto.Equal(got, push) {
		t.Fatalf("The push receipt must preserve the accepted source and observed remote tip: %v, %v.", got, err)
	}
}
