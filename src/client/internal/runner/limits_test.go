package runner

import (
	"testing"
	"time"
)

// The production limit of a guarded start's setup. It is pinned here, apart from the constant of the runner.
const runnerProductionGuardLimit = 120 * time.Second

// TestGuardStartupLimitSetting proves that Options.GuardStartupLimit bounds the setup of a guarded start, and that
// zero keeps the production limit. The scripted adapter reads the initialize request and never answers it, so the
// start never reports. The fixture's own deadline is 18 seconds.
func TestGuardStartupLimitSetting(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	silent := acpScript{}.expect("initialize", nil).wait("stay")

	t.Run("a short limit fails a start that never reports", func(t *testing.T) {
		t.Parallel()
		const limit = 2 * time.Second
		f := newRunnerFixture(t, build, 1, func(o *Options) { o.GuardStartupLimit = limit })
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, silent, false)
		began := time.Now()
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		start.require(t, runnerFail)
		elapsed := time.Since(began)
		if elapsed < limit {
			t.Fatalf("the silent start failed after %v, before its limit of %v", elapsed.Round(time.Millisecond), limit)
		}
		if elapsed > limit+6*time.Second {
			t.Fatalf("the silent start failed after %v, long after its limit of %v", elapsed.Round(time.Millisecond), limit)
		}
		f.failedStart(t, runnerAgent, runnerStart, runnerRun, 0)
		f.gone(t, runnerStart)
		f.requireSafeRelease(t)
	})

	t.Run("zero keeps the production limit", func(t *testing.T) {
		t.Parallel()
		if guardStartupLimit != runnerProductionGuardLimit {
			t.Fatalf("the production limit is %v, want %v", guardStartupLimit, runnerProductionGuardLimit)
		}
		f := newRunnerFixture(t, build, 1)
		if f.opts.GuardStartupLimit != 0 {
			t.Fatal("the fixture set a limit")
		}
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, silent, false)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		// Eight seconds is four times the short limit above and far below the production limit.
		select {
		case <-start.done:
			t.Fatalf("the silent start ended with %s before the production limit", start.result)
		case <-time.After(8 * time.Second):
		}
		start.pending(t)
	})
}
