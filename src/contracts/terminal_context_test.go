package contracts_test

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestOwnerTerminalContextRoundTrips(t *testing.T) {
	t.Parallel()
	context := &lgtmv1.OwnerShellContext{
		Directory: "/test/worktree", Command: "sleep",
		GitRef: &lgtmv1.OwnerShellContext_Branch{Branch: "main"},
	}
	for _, message := range []proto.Message{
		&lgtmv1.Terminal{OwnerShellContext: context},
		&lgtmv1.Terminal{Id: "legacy-terminal"},
		&lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_Attached{
			Attached: &lgtmv1.TerminalAttached{AttachId: "attachment", OwnerShellContext: context},
		}},
		&lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_OwnerShellContext{
			OwnerShellContext: &lgtmv1.OwnerShellContext{Directory: context.GetDirectory(), StartingDirectory: true},
		}},
		&linkv1.ServeRequest{Up: &linkv1.ServeRequest_TerminalContext{TerminalContext: &linkv1.TerminalContextReport{
			CallId: "call", Sequence: 9007199254740993, Directory: context.GetDirectory(),
			GitRef: &linkv1.TerminalContextReport_DetachedHead{DetachedHead: "af02d56092595fd52daeaa77effd0aa84a0f7ca04"},
		}}},
	} {
		wireRoundTrip(t, message.ProtoReflect())
	}
}
