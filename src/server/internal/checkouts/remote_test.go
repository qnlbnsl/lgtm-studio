package checkouts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type remoteMachines struct{ *fakeMachines }

func (remoteMachines) SupportsGitRemote(string, string) bool { return true }

func remoteFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	if err := f.db.Migrate(t.Context(), Migrations()); err != nil {
		t.Fatal(err)
	}
	f.git.machines = remoteMachines{f.machines}
	return f
}

func remoteRequest(operation webv1.GitRemoteOperation) *webv1.OperateGitRemoteRequest {
	return &webv1.OperateGitRemoteRequest{
		Checkout:  &webv1.CheckoutRef{Place: &webv1.CheckoutRef_AgentId{AgentId: lead}},
		Operation: operation, ExpectedBranch: "lgtm/checkout-flow", ExpectedHead: strings.Repeat("a", 40),
		Upstream: &webv1.GitUpstream{Remote: "origin", Ref: "refs/heads/feature"},
	}
}

func remoteAnswer(state linkv1.GitRemoteState, head string) machinecalls.Result {
	return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_GitRemote{
		GitRemote: &linkv1.GitRemoteResult{State: state, Head: proto.String(head)},
	}}}
}

func TestOperateGitRemoteFetchReplay(t *testing.T) {
	t.Parallel()
	f := remoteFixture(t)
	req := keyed(f, remoteRequest(remoteFetch))
	f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
		return remoteAnswer(linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED, req.Msg.GetExpectedHead()), nil
	}
	first, err := f.git.OperateGitRemote(t.Context(), req)
	if err != nil || first.Msg.GetState() != remoteSucceeded {
		t.Fatalf("The fetch did not succeed: %v, %v.", first, err)
	}
	f.exec("UPDATE agents SET worktree_path = NULL WHERE id = $1", lead)
	again, err := f.git.OperateGitRemote(t.Context(), req)
	if err != nil || !proto.Equal(first.Msg, again.Msg) {
		t.Fatalf("The replay did not return the same outcome: %v, %v.", again, err)
	}
	calls := f.machines.took()
	if len(calls) != 1 || calls[0].req.Call.GetCheckoutPath() != "/work/trees/lead" || !calls[0].req.Call.GetChanges() ||
		calls[0].req.Call.GetCallId() != first.Msg.GetOperationId() {
		t.Fatalf("A keyed fetch must dispatch once to the resolved worktree: %v.", calls)
	}
	req.Msg.Upstream.Ref = "refs/heads/other"
	if _, err := f.git.OperateGitRemote(t.Context(), req); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("Changing a used request key's upstream must be refused: %v.", err)
	}
}

func TestOperateGitRemoteRefusals(t *testing.T) {
	t.Parallel()
	f := remoteFixture(t)
	msg := remoteRequest(remotePush)
	main := proto.CloneOf(msg)
	main.Checkout = &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: mainCheck}}
	if _, err := f.git.OperateGitRemote(t.Context(), keyed(f, main)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The main checkout must be refused: %v.", err)
	}
	f.exec("UPDATE agents SET worktree_path = '/work/shop' WHERE id = $1", lead)
	if _, err := f.git.OperateGitRemote(t.Context(), keyed(f, msg)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The agent's alias of the main checkout must be refused: %v.", err)
	}
	f.exec("UPDATE agents SET worktree_path = '/work/trees/lead' WHERE id = $1", lead)
	msg.Upstream.Ref = "refs/heads/main"
	res, err := f.git.OperateGitRemote(t.Context(), keyed(f, msg))
	if err != nil || res.Msg.GetState() != remoteProtected {
		t.Fatalf("A push to the protected base must be refused: %v, %v.", res, err)
	}
	msg.Upstream = nil
	res, err = f.git.OperateGitRemote(t.Context(), keyed(f, msg))
	if err != nil || res.Msg.GetState() != remoteNoUpstream {
		t.Fatalf("A push without an upstream must be refused: %v, %v.", res, err)
	}
	msg = remoteRequest(webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PULL)
	f.exec("UPDATE agents SET state = 'working' WHERE id = $1", lead)
	res, err = f.git.OperateGitRemote(t.Context(), keyed(f, msg))
	if err != nil || res.Msg.GetState() != remoteBusy {
		t.Fatalf("A pull while the agent is working must be refused: %v, %v.", res, err)
	}
	f.exec("UPDATE agents SET state = 'idle' WHERE id = $1", lead)
	f.machines.online[machine] = false
	if _, err := f.git.OperateGitRemote(t.Context(), keyed(f, msg)); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("An offline machine must be distinguished from a Git failure: %v.", err)
	}
	msg.Upstream.Ref = "refs/heads/main:refs/heads/other"
	if _, err := f.git.OperateGitRemote(t.Context(), keyed(f, msg)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("An upstream must be one normalized branch ref: %v.", err)
	}
	if len(f.machines.took()) != 0 {
		t.Fatal("Refused operations must never reach the machine.")
	}
}

func TestOperateGitRemoteReconcilesLostReply(t *testing.T) {
	t.Parallel()
	f := remoteFixture(t)
	req := keyed(f, remoteRequest(webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PULL))
	f.machines.answer = func(call machineCall) (machinecalls.Result, error) {
		if !call.req.Call.GetGitRemote().GetReconcileOnly() {
			return machinecalls.Result{}, errors.New("The reply was lost.")
		}
		return remoteAnswer(linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED, strings.Repeat("b", 40)), nil
	}
	first, err := f.git.OperateGitRemote(t.Context(), req)
	if err != nil || first.Msg.GetState() != remoteUnknown {
		t.Fatalf("A lost reply must leave the pull uncertain: %v, %v.", first, err)
	}
	busy, err := f.git.OperateGitRemote(t.Context(), keyed(f, remoteRequest(remoteFetch)))
	if err != nil || busy.Msg.GetState() != remoteBusy || len(f.machines.took()) != 1 {
		t.Fatalf("A new key must wait until reconciliation: %v, %v.", busy, err)
	}
	reply, err := f.git.OperateGitRemote(t.Context(), req)
	if err != nil || reply.Msg.GetState() != remoteSucceeded || reply.Msg.GetOperationId() != first.Msg.GetOperationId() {
		t.Fatalf("The original key must settle by checking the earlier operation: %v, %v.", reply, err)
	}
	calls := f.machines.took()
	if len(calls) != 2 || calls[1].req.Call.GetChanges() ||
		!calls[1].req.Call.GetGitRemote().GetReconcileOnly() ||
		calls[1].req.Call.GetGitRemote().GetOperationId() != first.Msg.GetOperationId() {
		t.Fatalf("Reconciliation must check the existing operation without writing: %v.", calls)
	}
}

type remoteQueue struct {
	commands []*linkv1.Command
}

func (q *remoteQueue) EnqueueCommand(_ context.Context, _ *store.Tx, _ string, cmd *linkv1.Command, _ time.Duration) (string, error) {
	cmd.Id = "fixture-command"
	q.commands = append(q.commands, cmd)
	return cmd.GetId(), nil
}

func TestOperateGitRemoteQueuesOnePush(t *testing.T) {
	t.Parallel()
	f := remoteFixture(t)
	queue := new(remoteQueue)
	f.git.SetRemoteCommands(queue)
	f.git.SetGitSettings(func(_ context.Context, _ settings.Querier, projectID string) (settings.GitChoice, error) {
		if projectID != "p1" {
			t.Errorf("The Git choice was read for %q instead of the checkout's project.", projectID)
		}
		return settings.GitChoice{
			Repository: "owner/example", Identity: &linkv1.GitIdentity{Name: "Fixture"}, Mode: webv1.GithubMode_GITHUB_MODE_TOKEN,
		}, nil
	}, nil)
	t.Cleanup(func() {
		gitChoices.Delete(f.git.Service)
		gitMessageRead.Delete(f.git.Service)
	})

	req := keyed(f, remoteRequest(remotePush))
	first, err := f.git.OperateGitRemote(t.Context(), req)
	if err != nil || first.Msg.GetState() != remotePending || len(queue.commands) != 1 {
		t.Fatalf("The push must return one pending command: %v, %v.", first, err)
	}
	stage := keyed(f, &webv1.StageFilesRequest{Checkout: req.Msg.GetCheckout(), All: true})
	if _, err := f.git.StageFiles(t.Context(), stage); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("A local checkout mutation must wait for the active push: %v.", err)
	}
	cmd := queue.commands[0]
	if push := cmd.GetPushCheckout(); push.GetResolvedPath() != "/work/trees/lead" ||
		push.GetSpec().GetExpectedHead() != req.Msg.GetExpectedHead() ||
		push.GetSpec().GetUpstream().GetRef() != req.Msg.GetUpstream().GetRef() ||
		push.GetOperationId() != first.Msg.GetOperationId() {
		t.Fatalf("The command must bind the worktree, source head, upstream and operation: %v.", push)
	}
	remoteHead := strings.Repeat("b", 40)
	result := link.Settlement{MachineID: machine, Command: cmd, Outcome: link.OutcomeDone, PushBranch: &linkv1.PushBranchResult{
		LocalCommit: req.Msg.GetExpectedHead(), RemoteCommit: remoteHead,
		GitRemote: &linkv1.GitRemoteResult{State: linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED, Head: &remoteHead},
	}}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return SettleRemotePush(ctx, tx, result)
	}); err != nil {
		t.Fatal(err)
	}
	done, err := f.git.OperateGitRemote(t.Context(), req)
	if err != nil || done.Msg.GetState() != remoteSucceeded || done.Msg.GetHead() != remoteHead ||
		done.Msg.GetOperationId() != first.Msg.GetOperationId() || len(queue.commands) != 1 {
		t.Fatalf("The original request key must return the settled push and queue no other command: %v, %v.", done, err)
	}
}
