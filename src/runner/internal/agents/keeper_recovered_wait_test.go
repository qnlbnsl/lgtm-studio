package agents

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestRecoveredKeeperWithAFreeLeaseHoldsCommands covers finding m1 of the second review of the
// keeper. A keeper whose lease is free holds an end or a handover for the next runner, behind the
// reports that it held. While the next runner's reader still numbers those reports, a command of
// the agent waits in the runner, and is not handed to the keeper, whose agent is gone. Before the
// fix, the command went to the keeper at once, and the keeper of a handover answered a message
// "failed" although the runner was about to resume the same agent.
func TestRecoveredKeeperWithAFreeLeaseHoldsCommands(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("go").
		frame(runnerText("written while no runner was attached")).reply(acpFields{"stopReason": "end_turn"})
	f := newKeeperFixture(t, script)
	first, cancelFirst := f.open(t, "runner-run-one")
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	path := first.journalPath(runnerStart)
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
	done()
	cancelFirst()
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	if !guardFixtureWait(f.ctx, func() bool {
		held, err := keeperLeaseHeld(path)
		return err == nil && !held
	}) {
		t.Fatal("the keeper did not let go of its lease")
	}

	// The next runner's link has no space for the held output until the test opens the gate.
	gate := make(chan struct{})
	parked := make(chan struct{})
	var parkOnce sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	second, err := New(ctx, Options{
		StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
		Limit: 4, HelperExecutable: f.build.helper, RunID: "runner-run-two", Keepers: true,
		Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
		Emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			select {
			case <-gate:
			default:
				if event.GetThreadOutput() != nil {
					parkOnce.Do(func() { close(parked) })
					return 0, nil
				}
			}
			return f.buffer.emit(ctx, event)
		},
		SpaceAvailable: func() <-chan struct{} { return gate },
	})
	if err != nil {
		t.Fatal("the next runner's runner did not open")
	}
	f.buffer.mu.Lock()
	f.buffer.runner = second
	f.buffer.mu.Unlock()
	if err := second.Recover(f.ctx); err != nil {
		t.Fatalf("the next runner's runner did not recover: %v", err)
	}
	select {
	case <-parked:
	case <-f.ctx.Done():
		t.Fatal("the held output did not reach the next runner's link")
	}

	prompt := &linkv1.Command{Id: "prompt-while-held", Action: &linkv1.Command_Prompt{
		Prompt: &linkv1.Prompt{AgentId: runnerAgent, StartId: runnerStart, Turn: 2, Text: runnerNext},
	}}
	execute, err := second.Admit(prompt, func() bool { return true })
	if err != nil || execute == nil {
		t.Fatal("the runner did not admit the message")
	}
	link := keeperOf(second, runnerStart)
	link.mu.Lock()
	_, handed := link.waits[prompt.GetId()]
	link.mu.Unlock()
	if handed {
		t.Fatal("the message went to a keeper whose agent is gone before its held end was read")
	}

	close(gate)
	outcome, err := execute(f.ctx)
	if err != nil || outcome != actionFailed {
		t.Fatalf("the message ended with %s and %v, want failed after the agent's end", outcome, err)
	}
	end := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool {
		return e.GetAgentEnded() != nil
	}).GetAgentEnded()
	if end.GetReason() != reasonExited {
		t.Fatalf("the agent ended with %s, want exited", end.GetReason())
	}
	shutdown, done = context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := second.Shutdown(shutdown); err != nil {
		t.Fatalf("the next runner did not end: %v", err)
	}
}
