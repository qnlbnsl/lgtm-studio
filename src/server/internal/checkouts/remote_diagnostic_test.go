package checkouts

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestGitRemoteKeepsTheFailureInTheReceipt(t *testing.T) {
	t.Parallel()
	const diagnostic = "The remote refused the transfer."
	t.Run("Fetch", func(t *testing.T) {
		t.Parallel()
		f := remoteFixture(t)
		req := keyed(f, remoteRequest(remoteFetch))
		f.machines.answer = func(machineCall) (machinecalls.Result, error) {
			return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{
				Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_GIT_FAILED, Detail: diagnostic},
			}}}, nil
		}
		first, err := f.git.OperateGitRemote(t.Context(), req)
		if err != nil || first.Msg.GetState() != remoteFailed || first.Msg.GetFailure() != diagnostic {
			t.Fatalf("The first fetch receipt lost the Git failure: %v, %v.", first, err)
		}
		replay, err := f.git.OperateGitRemote(t.Context(), req)
		if err != nil || !proto.Equal(first.Msg, replay.Msg) || len(f.machines.took()) != 1 {
			t.Fatalf("The fetch replay changed the receipt or dispatched again: %v, %v.", replay, err)
		}
	})

	t.Run("Push without a service identity", func(t *testing.T) {
		t.Parallel()
		f := remoteFixture(t)
		queue := new(remoteQueue)
		f.git.SetRemoteCommands(queue)
		req := keyed(f, remoteRequest(remotePush))
		first, err := f.git.OperateGitRemote(t.Context(), req)
		if err != nil || first.Msg.GetState() != remotePending || len(queue.commands) != 1 {
			t.Fatalf("A configured upstream must be admitted without a service identity: %v, %v.", first, err)
		}
		result := link.Settlement{MachineID: machine, Command: queue.commands[0], Outcome: link.OutcomeFailed,
			PushBranch: &linkv1.PushBranchResult{Failure: diagnostic,
				GitRemote: &linkv1.GitRemoteResult{State: linkv1.GitRemoteState_GIT_REMOTE_STATE_FAILED}}}
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return SettleRemotePush(ctx, tx, result)
		}); err != nil {
			t.Fatal(err)
		}
		settled, err := f.git.OperateGitRemote(t.Context(), req)
		if err != nil || settled.Msg.GetState() != remoteFailed || settled.Msg.GetFailure() != diagnostic ||
			settled.Msg.GetOperationId() != first.Msg.GetOperationId() || len(queue.commands) != 1 {
			t.Fatalf("The settled push receipt must include the Git failure: %v, %v.", settled, err)
		}
	})
}
