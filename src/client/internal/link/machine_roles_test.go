package link

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

func TestTestOnlyCommandsCannotReachRunnerOrCheckout(t *testing.T) {
	prompt := sprint5Commands("/fixture/repo")[1]
	store := keptCommandAfterRestart(t, prompt, prompt.GetPrompt().GetStartId())
	f := newCommandFixture(t, store, nil, nil, nil)
	f.handler.applyState(&linkv1.MachineState{Approval: approvedApproval, Revision: 4, RunsTests: true})
	f.handler.setRunnerCommands(runnerCommandOptions{
		admit: func(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			t.Fatal("a test-only client admitted an agent command")
			return nil, nil
		},
	})
	f.handler.remoteLocator = &checkout.Locator{Workspace: t.TempDir(), StateDir: t.TempDir()}
	f.handler.remoteTokens = func(context.Context, string, string) (*linkv1.GetPushTokenResponse, error) {
		t.Error("a test-only client requested push credentials")
		return nil, nil
	}
	push := scanCommand(30, 1, tNow.Add(time.Minute))
	push.Action = &linkv1.Command_PushCheckout{PushCheckout: &linkv1.PushCheckout{
		FolderId: sprint5ID(25), OperationId: sprint5ID(26), ResolvedPath: "/fixture/repo",
		Spec: &linkv1.GitRemoteSpec{ExpectedBranch: "main", ExpectedHead: strings.Repeat("a", 40),
			Upstream: &linkv1.GitUpstream{Remote: "origin", Ref: "refs/heads/main"}},
	}}
	login := scanCommand(31, 1, tNow.Add(time.Minute))
	login.Action = beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil).Action
	for _, cmd := range []*linkv1.Command{prompt, push, login} {
		requireContinues(t, f, cmd)
		f.reply(t, cmd, commandUnsupported)
	}
	// A later role change must not turn an already refused attempt into work.
	f.handler.applyState(&linkv1.MachineState{Approval: approvedApproval, Revision: 5, RunsAgents: true})
	for _, cmd := range []*linkv1.Command{prompt, push, login} {
		retry := attemptCommand(cmd, 2)
		requireContinues(t, f, retry)
		f.reply(t, retry, commandUnsupported)
	}
}

type roleBackupCalls struct {
	linkv1connect.LinkServiceClient
	started chan struct{}
}

func (b *roleBackupCalls) ListSessionBackupTargets(context.Context, *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
	b.started <- struct{}{}
	return connect.NewResponse(&linkv1.ListSessionBackupTargetsResponse{}), nil
}

func TestAgentSideCallsFollowLiveRoleChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRunPeerFixture(t, protocols[0])
		backups := &roleBackupCalls{started: make(chan struct{}, 4)}
		previous := newCallLinkClient
		newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
			return backups, nil, nil
		}
		t.Cleanup(func() { newCallLinkClient = previous })
		f.opts.Calls = NewCalls()
		opened, stopped := make(chan struct{}, 4), make(chan struct{}, 4)
		f.opts.Serve = func(ctx context.Context, stream ServiceStream) error {
			opened <- struct{}{}
			<-ctx.Done()
			stopped <- struct{}{}
			return ctx.Err()
		}
		cancel, done := f.start(t)
		defer cancel()
		leg := f.next(t, 0)
		welcome := runWelcome(approvedApproval, 1, 0)
		welcome.State.RunsTests = true
		f.welcome(t, leg, welcome)
		requireEmpty(t, opened, "a test-only client opened the machine service stream")
		requireEmpty(t, backups.started, "a test-only client requested native backups")

		set := func(revision uint64, agents bool) {
			t.Helper()
			cmd := stateCommand(int(revision), time.Now().Add(time.Minute), revision, approvedApproval, "fixture machine")
			cmd.GetSetState().State.RunsTests = true
			cmd.GetSetState().State.RunsAgents = agents
			leg.send(t, commandFrame(cmd))
			wantCommandResult(t, sprint5ReadResult(t, leg).result, cmd, commandDone)
		}
		set(2, true)
		receiveNow(t, opened, "the Agents role did not open the machine service stream")
		receiveNow(t, backups.started, "the Agents role did not start native backups")
		set(3, false)
		receiveNow(t, stopped, "the service stream outlived the Agents role")
		requireEmpty(t, opened, "the service stream reopened without the Agents role")
		cancel()
		f.stop(t, done, nil)
	})
}
