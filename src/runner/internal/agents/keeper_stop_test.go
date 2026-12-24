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

// TestKeeperClientStopWhileAReportWaits covers issue 1871. A runner whose link has no space for a
// keeper's report stops on SIGTERM: the session cancels the agent supervisor's context first, and then shuts
// the agent supervisor down. The stop returns no fault, and the agent keeps running in its keeper. Before the
// fix, the stop treated the keeper as lost once its reader left, started a release that could not
// prove the keeper's group gone, and returned a fault, so the runner exited with status 1. A start
// whose AgentStarted waited, or whose start was at the checkpoint after the keeper's spawn, was
// also ended by the stop.
func TestKeeperClientStopWhileAReportWaits(t *testing.T) {
	t.Parallel()
	t.Run("OutputOfATurn", func(t *testing.T) {
		t.Parallel()
		script := acpAutoScript().turn(runnerGoal).frame(runnerText("a piece of the turn")).mark("first-read").
			wait("go").mark("after-stop").reply(acpFields{"stopReason": "end_turn"}).wait("stay")
		testKeeperClientStopWhileAReportWaits(t, script, func(event *linkv1.Event) bool {
			return event.GetThreadOutput() != nil
		})
	})
	t.Run("AgentStarted", func(t *testing.T) {
		t.Parallel()
		script := acpAutoScript().turn(runnerGoal).mark("first-read").
			wait("go").mark("after-stop").reply(acpFields{"stopReason": "end_turn"}).wait("stay")
		testKeeperClientStopWhileAReportWaits(t, script, func(event *linkv1.Event) bool {
			return event.GetAgentStarted() != nil
		})
	})
	t.Run("AfterKeeperSpawn", func(t *testing.T) {
		t.Parallel()
		script := acpAutoScript().turn(runnerGoal).mark("first-read").
			wait("go").mark("after-stop").reply(acpFields{"stopReason": "end_turn"}).wait("stay")
		testKeeperClientStopAt(t, script, nil, "after-guard-spawn")
	})
}

func testKeeperClientStopWhileAReportWaits(t *testing.T, script acpScript, park func(*linkv1.Event) bool) {
	testKeeperClientStopAt(t, script, park, "")
}

// testKeeperClientStopAt stops the runner while a report that park matches waits for space, or
// while the runner's checkpoint hold is held.
func testKeeperClientStopAt(t *testing.T, script acpScript, park func(*linkv1.Event) bool, hold string) {
	f := newKeeperFixture(t, script)
	parked := make(chan struct{})
	var parkOnce sync.Once
	full := make(chan struct{}) // The link never announces space.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, Options{
		StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
		Limit: 4, HelperExecutable: f.build.helper, RunID: "runner-run-one", Keepers: true,
		Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
		Checkpoint: func(ctx context.Context, name, _, _ string, _ uint64) error {
			if name != hold {
				return nil
			}
			parkOnce.Do(func() { close(parked) })
			<-ctx.Done()
			return ctx.Err()
		},
		Emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			if park != nil && park(event) {
				parkOnce.Do(func() { close(parked) })
				return 0, nil
			}
			return f.buffer.emit(ctx, event)
		},
		SpaceAvailable: func() <-chan struct{} { return full },
	})
	if err != nil {
		t.Fatal("the runner's runner did not open")
	}
	f.buffer.mu.Lock()
	f.buffer.runner = r
	f.buffer.mu.Unlock()
	if err := r.Recover(f.ctx); err != nil {
		t.Fatalf("the runner's runner did not recover: %v", err)
	}

	// The start command runs under a context of the session, which the stop cancels.
	command, endCommand := context.WithCancel(ctx)
	defer endCommand()
	execute, err := r.Admit(runnerStartCommand(runnerAgent, runnerStart, f.dir, nil), func() bool { return true })
	if err != nil || execute == nil {
		t.Fatal("the runner did not admit the start")
	}
	started := make(chan struct{})
	go func() {
		defer close(started)
		_, _ = execute(command)
	}()
	f.marker(t, "first-read")
	select {
	case <-parked:
	case <-f.ctx.Done():
		t.Fatal("the keeper's report or the held checkpoint did not reach the runner")
	}
	record := f.record(t, r)

	// SIGTERM: the session cancels its context, and then shuts the runner down. The session stops
	// its link before the runner, so a reader that waited for space has left by then. The contexts
	// of the command and of the runner end one after the other, and the command can be first.
	endCommand()
	<-started
	cancel()
	if park != nil && !guardFixtureWait(f.ctx, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		l := r.leads[runnerStart]
		return l == nil || l.keeper == nil || l.keeper.conn.done()
	}) {
		t.Fatal("the keeper's reader did not leave when the runner stopped")
	}
	r.mu.Lock()
	reason := r.leads[runnerStart].endReason
	r.mu.Unlock()
	if reason != 0 {
		t.Fatalf("the runner's stop asked the keeper to end the agent with %s", reason)
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := r.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner's stop returned %v, want no fault", err)
	}
	if f.buffer.find(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil || e.GetAgentStartFailed() != nil }) != nil {
		t.Fatal("the runner's stop ended the agent")
	}
	if !keeperAlive(record) {
		t.Fatal("the keeper ended with the runner")
	}
	// The agent goes on in its keeper after the runner is gone.
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	f.marker(t, "after-stop")
}
