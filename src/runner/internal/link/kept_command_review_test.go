package link

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keptCommandAfterRestart begins a command of an agent in one process, writes its start as the
// link does before it hands the command to the keeper, and opens the store of the next process,
// which attached the keeper of start.
func keptCommandAfterRestart(t *testing.T, cmd *linkv1.Command, start string) *Store {
	t.Helper()
	f, _ := newState(t)
	s := mustCreate(t, f, StoreOptions{})
	// The earlier process took the command a minute before its expiry.
	if d, _, err := s.Begin(receiptCommand(cmd), cmd.GetExpiresAt().AsTime().Add(-time.Minute)); err != nil || d != DecisionRun {
		t.Fatalf("Begin gave %v, %v", d, err)
	}
	if err := s.markAgentCommand(cmd.GetId(), agentCommandStart(cmd)); err != nil {
		t.Fatalf("the start of a running command was not written: %v", err)
	}
	s = reopen(t, f, s, StoreOptions{})
	t.Cleanup(func() { _ = s.Close() })
	if err := s.prepareRun(); err != nil {
		t.Fatal(err)
	}
	s.setKeptStarts(func(kept string) bool { return kept == start })
	return s
}

// An AnswerRequest of a kept agent that the runner took before a restart is handed to the keeper
// again, as the other commands of an agent are. Review runner-link-app, finding M1.
func TestKeptAnswerRequestIsHandedToItsKeeperAgain(t *testing.T) {
	t.Parallel()
	start := sprint5ID(41)
	answer := scanCommand(42, 1, tNow.Add(2*time.Minute))
	answer.Action = &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
		AgentId: sprint5ID(40), StartId: start, Request: 3,
		Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW},
	}}
	if got := agentCommandStart(answer); got != start {
		t.Fatalf("the start of an AnswerRequest was %q, want %q", got, start)
	}
	s := keptCommandAfterRestart(t, answer, start)
	if d, _, err := s.Begin(receiptCommand(answer), tNow); err != nil || d != DecisionRun {
		t.Fatalf("an AnswerRequest of a kept start gave %v, %v after a restart, want it handed to the keeper", d, err)
	}
}

// A command that an earlier process handed to a keeper is handed to that keeper again after a
// restart, even when its expiry passed meanwhile. Only the keeper knows whether it took the
// command, and a recorded result comes before every rule of expiry. Review runner-link-app,
// finding M2.
func TestAdoptedCommandPastItsExpiryReachesTheRunner(t *testing.T) {
	t.Parallel()
	prompt := sprint5Commands("/fixture/repo")[1]
	prompt.ExpiresAt = timestamppb.New(tNow.Add(-time.Minute))
	start := prompt.GetPrompt().GetStartId()
	s := keptCommandAfterRestart(t, prompt, start)

	f := newCommandFixture(t, s, nil, nil, nil)
	f.handler.state = &linkv1.MachineState{Revision: 1, Approval: linkv1.Approval_APPROVAL_APPROVED}
	admitted := make(chan bool, 1)
	f.handler.setRunnerCommands(runnerCommandOptions{
		admit: func(got *linkv1.Command, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			if !proto.Equal(got, prompt) {
				t.Error("the runner did not receive the adopted command unchanged")
			}
			// The runner applies the expiry only when the keeper never took the command.
			admitted <- canStart()
			return func(context.Context) (linkv1.CommandOutcome, error) { return commandDone, nil }, nil
		},
	})
	requireContinues(t, f, prompt)
	select {
	case reply := <-f.replies:
		t.Fatalf("the adopted command was answered %s before the runner had it", reply.result.GetOutcome())
	default:
	}
	select {
	case canStart := <-admitted:
		if canStart {
			t.Fatal("the runner was told that an expired command may still start")
		}
	default:
		t.Fatal("the adopted command never reached the runner")
	}
	completion := <-f.handler.runnerCompletions()
	if completion.id != prompt.GetId() || completion.outcome != commandDone || completion.err != nil {
		t.Fatalf("the runner's outcome was %v, %v for %q", completion.outcome, completion.err, completion.id)
	}

	// A fresh command past its expiry is still answered expired without reaching the runner.
	fresh := sprint5AnotherCommand(prompt, 43)
	requireContinues(t, f, fresh)
	f.reply(t, fresh, commandExpired)
	select {
	case <-admitted:
		t.Fatal("a fresh expired command reached the runner")
	default:
	}
}
