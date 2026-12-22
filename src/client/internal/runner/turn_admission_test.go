package runner

import (
	"sync"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Issue 1767: an exact cancellation gets ten seconds from its admission to acquire the writer
// and deliver its frame. A cancellation that waits for the lifecycle lock past that bound
// writes no frame, and its agent ends with the reason other before the cancellation is done.
func TestCancelDeadlineCountsFromAdmission(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	f := newRunnerFixture(t, build, 2)
	dir := f.repo(t, "lead")
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay"), true)
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
	f.marker(t, dir, "first-read")
	f.liveChild(t, dir, runnerStart)
	wire := f.wire(t, runnerStart)
	full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })

	// The held lock stands for a journal write on a stalled disk, which keeps the admitted
	// cancellation from running.
	f.runner.mu.Lock()
	var unlock sync.Once
	release := func() { unlock.Do(f.runner.mu.Unlock) }
	// A failed check below must not leave the lock held for the fixture's cleanup.
	defer release()
	cancel := f.cancel(t, "late-cancel", runnerStart, 1)
	deadline := f.clock.active(t, f.ctx)
	deadline.fire()
	cancel.pending(t)
	release()

	e := f.waitAttempt(t, full)
	f.requireTeardown(t, e, runnerOther)
	cancel.pending(t)
	if wire.cancelWrites.Load() != 0 {
		t.Fatal("a cancellation wrote its frame after its deadline from admission")
	}
	f.reports.unblock()
	cancel.require(t, runnerDone)
	f.ended(t, runnerAgent, runnerStart, runnerRun, runnerOther)
}
