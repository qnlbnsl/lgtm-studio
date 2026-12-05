package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// TestCloseWhenIdleCrossesTheLink checks that the link runs CloseWhenIdle on the runner and sends
// and replays the keeper's answer within its bounds (item X4 of the interactive parity design).
func TestCloseWhenIdleCrossesTheLink(t *testing.T) {
	command := func(agent, start string) *linkv1.Command {
		return &linkv1.Command{Id: "close", Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{AgentId: agent, StartId: start}}}
	}
	if kind, err := runnerCommandKind(command(testAgentID, testStartID)); err != nil || kind != runnerCloseWhenIdle {
		t.Fatalf("the link did not take CloseWhenIdle for the runner: %v, %v", kind, err)
	}
	if _, err := runnerCommandKind(command("", testStartID)); err != ErrInvalidCommand {
		t.Fatal("the link took CloseWhenIdle without an agent")
	}

	closing := func(fence uint64, outcome linkv1.IdleCloseOutcome) *linkv1.Event {
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: &linkv1.AgentIdleClose{
			AgentId: testAgentID, StartId: testStartID, RunId: testRunID, WriterFence: fence, Outcome: outcome,
		}}}
	}
	filter := NewOutgoingFilter()
	for _, valid := range []*linkv1.Event{closing(1, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING), closing(7, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE)} {
		if _, err := filter.filterReport(proto.CloneOf(valid)); err != nil || !validAgentReport(valid) {
			t.Fatalf("the link refused %v: %v", valid.GetAgentIdleClose(), err)
		}
	}
	for _, invalid := range []*linkv1.Event{closing(0, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING), closing(1, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_UNSPECIFIED)} {
		if _, err := filter.filterReport(proto.CloneOf(invalid)); err == nil || validAgentReport(invalid) {
			t.Fatalf("the link took %v", invalid.GetAgentIdleClose())
		}
	}
}
