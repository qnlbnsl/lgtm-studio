package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// TestCloseWhenIdleCrossesTheLink checks that the link runs CloseWhenIdle on the runner and sends
// and replays the keeper's answer within its bounds (item X4 of the interactive parity design).
func TestCloseWhenIdleCrossesTheLink(t *testing.T) {
	t.Parallel()
	command := func(agent, start string) *linkv1.Command {
		return &linkv1.Command{Id: "close", Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{AgentId: agent, StartId: start}}}
	}
	if kind, err := runnerCommandKind(command(testAgentID, testStartID)); err != nil || kind != runnerCloseWhenIdle {
		t.Fatalf("the link did not take CloseWhenIdle for the runner: %v, %v", kind, err)
	}
	if _, err := runnerCommandKind(command("", testStartID)); err != ErrInvalidCommand {
		t.Fatal("the link took CloseWhenIdle without an agent")
	}

	closing := func(fence uint64, outcome linkv1.IdleCloseOutcome, cause ...string) *linkv1.Event {
		report := &linkv1.AgentIdleClose{AgentId: testAgentID, StartId: testStartID, RunId: testRunID, WriterFence: fence, Outcome: outcome}
		if len(cause) != 0 {
			report.Cause = cause[0]
		}
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: report}}
	}
	// The second review: NOT_IDLE may name the keeper's cause; CLOSING names none.
	unsaved := "The machine could not save the decision to keep the checkout."
	filter := NewOutgoingFilter()
	for _, valid := range []*linkv1.Event{closing(1, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING), closing(7, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE),
		closing(7, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, unsaved)} {
		if _, err := filter.filterReport(proto.CloneOf(valid)); err != nil || !validAgentReport(valid) {
			t.Fatalf("the link refused %v: %v", valid.GetAgentIdleClose(), err)
		}
	}
	for _, invalid := range []*linkv1.Event{closing(0, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING), closing(1, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_UNSPECIFIED),
		closing(1, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING, unsaved),
		closing(1, linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, string(make([]byte, 1025)))} {
		if _, err := filter.filterReport(proto.CloneOf(invalid)); err == nil || validAgentReport(invalid) {
			t.Fatalf("the link took %v", invalid.GetAgentIdleClose())
		}
	}
}
