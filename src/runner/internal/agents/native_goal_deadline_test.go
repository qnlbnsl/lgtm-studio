package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestNativeGoalWithoutAReceiptEndsTheStart checks finding M2 of the second review of x8. The
// program loses the goal that the keeper typed, so no prompt hook names it. At the receipt's
// deadline the start ends as errored with the reason of a start that did not finish in time, and
// the agent does not stay working.
func TestNativeGoalWithoutAReceiptEndsTheStart(t *testing.T) {
	// Serial because the keeper shares this setting.
	previous := nativeReturnReceiptLimit
	if previous != 10*time.Second {
		t.Fatalf("Default receipt deadline = %v", previous)
	}
	nativeReturnReceiptLimit = 250 * time.Millisecond
	t.Cleanup(func() { nativeReturnReceiptLimit = previous })
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	native := nativeFixture(t)
	f := newRunnerFixture(t, buildACPFixture(t), 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "LOSE the goal"
	began := time.Now()
	start := f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil)
	<-start.done
	start.require(t, runnerDone)
	ended := waitRow(t, f, "the end of the start", func(row *linkv1.Event) bool { return row.GetAgentEnded() != nil }).GetAgentEnded()
	if ended.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT {
		t.Fatalf("The start ended with %v, want the reason of a start that did not finish in time.", ended.GetReason())
	}
	if waited := time.Since(began); waited < nativeReturnReceiptLimit {
		t.Fatalf("The start ended after %v, before the receipt's deadline.", waited)
	}
	for _, row := range f.reports.snapshot() {
		if row.GetTurnEnded().GetTurn() == 1 && row.GetTurnEnded().GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			t.Fatal("The lost goal's turn ended as finished.")
		}
	}
}
