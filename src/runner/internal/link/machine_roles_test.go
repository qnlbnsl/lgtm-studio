package link

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testrun"
)

func TestTestRoleLossStopsPartialJobWithoutWaitingForServer(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not admit test jobs.")
	}
	for _, reason := range []string{"role", "approval"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			r, err := testrun.New(testrun.Options{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Shutdown()
			ended := make(chan *linkv1.TestPartEnded, 1)
			r.Bind(func(_ context.Context, event *linkv1.Event) (uint64, error) {
				ended <- event.GetTestPartEnded()
				return 1, nil
			})
			h := &commandHandler{tests: r}
			h.applyState(&linkv1.MachineState{Revision: 1, Approval: approvedApproval, RunsTests: true})
			id := sprint5ID(27)
			part := &linkv1.Command{Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
				JobId: id, Pages: 2, Items: []string{"first"},
			}}}
			if h.runTestCommand(part) != outcomeDone || !r.Busy() {
				t.Fatal("The runner did not hold the first page.")
			}
			h.applyState(&linkv1.MachineState{Revision: 2, Approval: approvedApproval, RunsTests: true, TestSlots: 2})
			state := &linkv1.MachineState{Revision: 3, Approval: approvedApproval, RunsAgents: true}
			if reason == "approval" {
				state.Approval, state.RunsTests = linkv1.Approval_APPROVAL_WAITING, true
			}
			h.applyState(state)
			select {
			case event := <-ended:
				if event.GetJobId() != id || event.GetFault() != linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED {
					t.Fatalf("Unexpected end of the partial job: %v", event)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("The runner kept the partial job after losing permission.")
			}
			if reason == "role" {
				stop := &linkv1.Command{Action: &linkv1.Command_StopTestJob{StopTestJob: &linkv1.StopTestJob{JobId: id}}}
				if h.runTestCommand(stop) != outcomeDone || h.runTestCommand(part) != outcomeUnsupported {
					t.Fatal("After role loss only a stop may be accepted.")
				}
			}
		})
	}
}

func TestTestOnlyCommandsCannotReachRunnerOrCheckout(t *testing.T) {
	t.Parallel()
	prompt := sprint5Commands("/fixture/repo")[1]
	store := keptCommandAfterRestart(t, prompt, prompt.GetPrompt().GetStartId())
	f := newCommandFixture(t, store, nil, nil, nil)
	f.handler.applyState(&linkv1.MachineState{Approval: approvedApproval, Revision: 4, RunsTests: true})
	f.handler.setRunnerCommands(runnerCommandOptions{
		admit: func(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			t.Fatal("a test-only runner admitted an agent command")
			return nil, nil
		},
	})
	f.handler.remoteLocator = &checkout.Locator{Workspace: t.TempDir(), StateDir: t.TempDir()}
	f.handler.remoteTokens = func(context.Context, string, string) (*linkv1.GetPushTokenResponse, error) {
		t.Error("a test-only runner requested push credentials")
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
	// Serial. This case changes the shared newCallLinkClient setting.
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
		requireEmpty(t, opened, "a test-only runner opened the machine service stream")
		requireEmpty(t, backups.started, "a test-only runner requested native backups")

		set := func(revision uint64, agents, previews bool) {
			t.Helper()
			cmd := stateCommand(int(revision), time.Now().Add(time.Minute), revision, approvedApproval, "fixture machine")
			cmd.GetSetState().State.RunsTests = true
			cmd.GetSetState().State.RunsAgents = agents
			cmd.GetSetState().State.RunsPreviews = previews
			leg.send(t, commandFrame(cmd))
			wantCommandResult(t, sprint5ReadResult(t, leg).result, cmd, commandDone)
		}
		set(2, true, false)
		receiveNow(t, opened, "the Agents role did not open the machine service stream")
		receiveNow(t, backups.started, "the Agents role did not start native backups")
		set(3, false, false)
		receiveNow(t, stopped, "the service stream outlived the Agents role")
		requireEmpty(t, opened, "the service stream reopened without permission")
		set(4, false, true)
		receiveNow(t, opened, "Preview did not open the machine service stream")
		requireEmpty(t, backups.started, "Preview requested native backups")
		set(5, false, false)
		receiveNow(t, stopped, "the service stream outlived Preview")
		cancel()
		f.stop(t, done, nil)
	})
}
