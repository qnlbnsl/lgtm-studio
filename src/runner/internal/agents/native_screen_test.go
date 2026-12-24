package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

func TestInteractiveScreenWaitsForTheOwnersDraft(t *testing.T) {
	t.Parallel()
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
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "Open"
	start := f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil)
	<-start.done
	if start.err != nil {
		t.Fatalf("start action: %v, reports: %v", start.err, f.reports.snapshot())
	}
	start.require(t, runnerDone)
	waitRow(t, f, "goal to end", func(row *linkv1.Event) bool { return row.GetTurnEnded().GetTurn() == 1 })

	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	page, err := manager.Attach(f.ctx, request.GetTerminalId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	defer context.AfterFunc(f.ctx, func() { _ = page.Close() })()
	readUntil := func(want string) {
		t.Helper()
		var seen strings.Builder
		for !strings.Contains(seen.String(), want) {
			chunk, err := page.Receive()
			if err != nil {
				t.Fatal(err)
			}
			seen.Write(chunk.Data)
		}
	}
	write := func(keys string) {
		t.Helper()
		if err := page.Write([]byte(keys)); err != nil {
			t.Fatal(err)
		}
	}
	write("DIALOG")
	readUntil("Quick safety check")
	waiting := waitRow(t, f, "the dialog", func(row *linkv1.Event) bool {
		return row.GetAgentTerminal().GetState() == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	}).GetAgentTerminal()
	if !strings.Contains(waiting.GetDialogText(), "Quick safety check") {
		t.Fatalf("the report held %q", waiting.GetDialogText())
	}
	write("\r")
	readUntil("❯ ")
	write("owner draft")
	readUntil("owner draft")
	prompt := f.prompt(t, runnerStart, 2, "Queued text")
	// The resize is a second observation of the live program while the draft remains in place.
	if err := manager.Resize(f.ctx, request.GetTerminalId(), 100, 30); err != nil {
		t.Fatal(err)
	}
	readUntil("resize 100x30")
	prompt.pending(t)
	write("\x15")
	prompt.require(t, runnerDone)
	readUntil("answer to Queued text")
}

func TestNativeStateKeepsHooksAndRecognizesOverlays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		hook  linkv1.AgentTerminalState
		drawn screen.Observation
		want  linkv1.AgentTerminalState
	}{
		{nativeWorking, screen.Observation{State: screen.Idle}, nativeWorking},
		{nativeIdle, screen.Observation{State: screen.Working}, nativeIdle},
		{nativeWorking, screen.Observation{State: screen.Waiting}, nativeWaiting},
		{nativeWorking, screen.Observation{Overlay: true}, 0},
		{0, screen.Observation{State: screen.Working}, nativeWorking},
		{0, screen.Observation{State: screen.Idle}, nativeIdle},
		{0, screen.Observation{}, 0},
	} {
		if got := nativeState(tc.hook, tc.drawn); got != tc.want {
			t.Errorf("hook %s and screen %+v give %s, want %s", tc.hook, tc.drawn, got, tc.want)
		}
	}
}

func TestNativeCancelNeedsEvidenceAndReportsTimeoutAsFault(t *testing.T) {
	t.Parallel()
	turn := &nativeTurn{t: newRunnerTurn(2), cancelled: true, typing: true, cancelDone: make(chan struct{})}
	for _, next := range []screen.State{screen.Idle, screen.Unknown, screen.Working, screen.Unknown} {
		if turn.cancelConfirmed(next, true) {
			t.Fatalf("a cancel was confirmed by %v", next)
		}
	}
	if !turn.cancelConfirmed(screen.Idle, true) {
		t.Fatal("the editor returned after working without confirming the cancellation")
	}
	deadline := make(chan time.Time)
	close(deadline)
	var report *linkv1.TurnEnded
	r := &Runner{ctx: t.Context(), opts: Options{
		NewCancelTimer: func(time.Duration) (<-chan time.Time, func()) { return deadline, func() {} },
		Emit: func(_ context.Context, e *linkv1.Event) (uint64, error) {
			report = e.GetTurnEnded()
			return 1, nil
		},
	}}
	started := make(chan struct{})
	close(started)
	s := &nativeSession{r: r, l: &lead{startNumber: started}, turn: turn, working: true}
	outcome, err := s.awaitNativeCancel(t.Context(), turn, nativeCancelLimit)
	if err != nil || outcome != actionFailed || report.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FAILED ||
		report.GetErrorMessage() == "" || !s.working {
		t.Fatalf("unconfirmed cancellation = %s, %v, %v, working=%v", outcome, err, report, s.working)
	}
}
