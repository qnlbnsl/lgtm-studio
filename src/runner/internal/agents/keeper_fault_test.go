package agents

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestKeeperRefusedReportEndsTheAgentOnce covers finding M1 of the second review of the client's
// keeper, and the Steer of issue 1872 that never settled. The link refuses one report of a kept
// start while the client runs. The client ends the agent with the reason "other": the keeper
// receives EndNow, its GroupGone reaches the client, the start's end is numbered once, and the
// keeper exits. A command that waits for the keeper's answer is answered, because the link to the
// keeper is marked gone. Before the fix, the client's reader closed the connection at once, the
// keeper could miss EndNow, no release started, and a waiting command waited for ever.
func TestKeeperRefusedReportEndsTheAgentOnce(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).frame(runnerText("a refused piece")).mark("first-read").wait("stay")
	f := newKeeperFixture(t, script)
	var refuseOnce sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(ctx, Options{
		StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
		Limit: 4, HelperExecutable: f.build.helper, RunID: "client-run-one", Keepers: true,
		Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
		Emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			refused := false
			if event.GetThreadOutput() != nil {
				refuseOnce.Do(func() { refused = true })
			}
			if refused {
				return 0, errors.New("the link refuses the report")
			}
			return f.buffer.emit(ctx, event)
		},
	})
	if err != nil {
		t.Fatal("the client's runner did not open")
	}
	f.buffer.mu.Lock()
	f.buffer.runner = r
	f.buffer.mu.Unlock()
	if err := r.Recover(f.ctx); err != nil {
		t.Fatalf("the client's runner did not recover: %v", err)
	}
	if outcome := run(t, f.ctx, r, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	record := f.record(t, r)
	r.mu.Lock()
	link := r.leads[runnerStart].keeper
	r.mu.Unlock()

	ended := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	if ended.GetAgentEnded().GetReason() != reasonOther {
		t.Fatalf("the agent ended with %s, want the reason other", ended.GetAgentEnded().GetReason())
	}
	select {
	case <-link.gone:
	default:
		t.Fatal("the link to the keeper is not marked gone, so a waiting command is never answered")
	}
	if !guardFixtureWait(f.ctx, func() bool { return !keeperAlive(record) }) {
		t.Fatal("the keeper did not exit after its agent ended")
	}
	ends := 0
	f.buffer.mu.Lock()
	for _, row := range f.buffer.rows {
		if row.GetAgentEnded() != nil || row.GetAgentStartFailed() != nil {
			ends++
		}
	}
	f.buffer.mu.Unlock()
	if ends != 1 {
		t.Fatalf("the start's end was numbered %d times, want once", ends)
	}
	// The refused report is a fault of the client, which its stop still returns.
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := r.Shutdown(shutdown); errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("the client did not stop")
	}
}
