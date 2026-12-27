package agents

import (
	"context"
	"sync"
	"testing"
	"time"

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

// A runner that reattached a start can stop while the AgentStarted of the start waits for space and a
// stop is pending. The end that it leaves for the next runner is no proof of a start without work.
func TestShutdownBeforeAStoppedStartIsNumbered(t *testing.T) {
	// Serial. The keeper outlives the first runner, and the shutdown ends its process group.
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay"))
	open := func(run string) (*Runner, context.CancelFunc, <-chan struct{}) {
		ctx, cancel := context.WithCancel(context.Background())
		parked, full := make(chan struct{}), make(chan struct{})
		var parking sync.Once
		r, err := New(ctx, Options{
			StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
			Limit: 4, HelperExecutable: f.build.helper, RunID: run, Keepers: true,
			Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
			Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
			Emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
				if event.GetAgentStarted() != nil {
					parking.Do(func() { close(parked) })
					return 0, nil
				}
				return f.buffer.emit(ctx, event)
			},
			SpaceAvailable: func() <-chan struct{} { return full },
		})
		if err != nil {
			t.Fatal(err)
		}
		f.buffer.mu.Lock()
		f.buffer.runner = r
		f.buffer.mu.Unlock()
		if err := r.Recover(f.ctx); err != nil {
			t.Fatal(err)
		}
		return r, cancel, parked
	}
	waitParked := func(parked <-chan struct{}) {
		t.Helper()
		select {
		case <-parked:
		case <-f.ctx.Done():
			t.Fatal("the AgentStarted did not reach the runner")
		}
	}
	// end stops a runner as SIGTERM does: its context ends first, and its reader leaves the keeper.
	end := func(r *Runner, cancel context.CancelFunc) {
		t.Helper()
		link := keeperOf(r, runnerStart)
		cancel()
		if !guardFixtureWait(f.ctx, link.conn.done) {
			t.Fatal("the reader did not leave the keeper")
		}
		shutdown, done := context.WithTimeout(f.ctx, 20*time.Second)
		defer done()
		if err := r.Shutdown(shutdown); err != nil {
			t.Fatalf("the runner did not end: %v", err)
		}
	}

	first, cancel, parked := open("runner-run-one")
	start, err := first.Admit(runnerStartCommand(runnerAgent, runnerStart, f.dir, nil), func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = start(f.ctx) }()
	waitParked(parked)
	end(first, cancel)

	second, cancel, parked := open("runner-run-two")
	waitParked(parked)
	if _, err := second.Admit(&linkv1.Command{Id: "stop", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	// The keeper ends its agent, and its reports wait behind the AgentStarted.
	if !guardFixtureWait(f.ctx, func() bool {
		held, err := keeperLeaseHeld(second.journalPath(runnerStart))
		return err == nil && !held
	}) {
		t.Fatal("the keeper did not end its agent")
	}
	end(second, cancel)

	_, cancel = f.open(t, "runner-run-three")
	defer cancel()
	ended := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
	if ended.GetReason() != reasonExited {
		t.Errorf("the agent ended with %s, want %s", ended.GetReason(), reasonExited)
	}
	if f.buffer.find(func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }) != nil {
		t.Error("the start was numbered, so the case proves nothing")
	}
}
