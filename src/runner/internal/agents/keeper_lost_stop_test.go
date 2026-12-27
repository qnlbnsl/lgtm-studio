package agents

import (
	"testing"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The server takes a stop without an AgentStarted as the proof that the agent did no work. A keeper
// that dies while a stop is pending can have held that report, so its end proves nothing (issue 2748).
func TestStopOfAStartWhoseKeeperDies(t *testing.T) {
	// Serial. The cases signal the keeper and the process group of the agent.
	for _, tc := range []struct {
		name    string
		dies    bool
		reason  linkv1.AgentReportReason
		outcome linkv1.CommandOutcome
	}{
		{"keeper names the end", false, reasonStopped, actionFailed},
		{"keeper dies", true, reasonExited, actionInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newKeeperFixture(t, acpScript{}.initialize().expect("session/new", nil).mark("opening").wait("open"))
			r, cancel := f.open(t, "runner-run-one")
			defer cancel()
			start, err := r.Admit(runnerStartCommand(runnerAgent, runnerStart, f.dir, nil), func() bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			answered := make(chan linkv1.CommandOutcome, 1)
			go func() {
				outcome, _ := start(f.ctx)
				answered <- outcome
			}()
			f.marker(t, "opening")
			if !guardFixtureWait(f.ctx, func() bool { return keeperOf(r, runnerStart) != nil }) {
				t.Fatal("the runner did not attach its keeper")
			}
			record := f.record(t, r)
			if tc.dies {
				// A stopped process takes the stop from no socket, so it names no end before it dies.
				if err := unix.Kill(record.KeeperPID, unix.SIGSTOP); err != nil {
					t.Fatal(err)
				}
			}
			stop, err := r.Admit(&linkv1.Command{Id: "stop", Action: &linkv1.Command_StopAgent{
				StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
			}}, func() bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			if tc.dies {
				if err := unix.Kill(record.KeeperPID, unix.SIGKILL); err != nil {
					t.Fatal(err)
				}
			}
			if outcome, err := stop(f.ctx); err != nil || outcome != actionDone {
				t.Fatalf("the stop ended with %s and %v", outcome, err)
			}
			select {
			case outcome := <-answered:
				if outcome != tc.outcome {
					t.Errorf("the start was answered with %s, want %s", outcome, tc.outcome)
				}
			case <-f.ctx.Done():
				t.Fatal("the start was not answered")
			}
			ended := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
			if ended.GetReason() != tc.reason {
				t.Errorf("the agent ended with %s, want %s", ended.GetReason(), tc.reason)
			}
			if f.buffer.find(func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil || e.GetAgentStartFailed() != nil }) != nil {
				t.Error("the runner reported a start as well")
			}
		})
	}
}
