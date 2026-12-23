package link

import (
	"testing"
)

// A StartAgent that an earlier process began is handed to the agent supervisor again when this process
// attached the keeper of that start. A runner that restarts while an agent is still starting
// therefore does not answer the start as interrupted, which would end the agent (finding M1 of the
// conformance review of full survival). The start of a StartAgent is its own command identifier.
func TestKeptStartAgentIsHandedToItsKeeperAgain(t *testing.T) {
	t.Parallel()
	start := sprint5Commands("/fixture/repo")[0]
	if got := agentCommandStart(start); got != start.GetId() {
		t.Fatalf("the start of a StartAgent was %q, want its command identifier %q", got, start.GetId())
	}
	s := keptCommandAfterRestart(t, start, start.GetId())
	if d, _, err := s.Begin(receiptCommand(start), tNow); err != nil || d != DecisionRun {
		t.Fatalf("a StartAgent whose keeper this process attached gave %v, %v after a restart, want it handed to the runner", d, err)
	}

	// A StartAgent whose keeper is gone is still answered interrupted.
	other := sprint5AnotherCommand(start, 60)
	s = keptCommandAfterRestart(t, other, sprint5ID(61))
	if d, _, err := s.Begin(receiptCommand(other), tNow); err != nil || d != DecisionInterrupted {
		t.Fatalf("a StartAgent without its keeper gave %v, %v after a restart, want interrupted", d, err)
	}
}
