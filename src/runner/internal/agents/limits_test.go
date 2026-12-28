package agents

import (
	"context"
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
		var deadline time.Time
		f := newRunnerFixture(t, build, 1, func(o *Options) {
			o.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
				if spec.StartupLimit != 0 {
					t.Errorf("Guard received an override of %v", spec.StartupLimit)
				}
				deadline, _ = ctx.Deadline()
				return nil, errGuardAdapter
			}
		})
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, silent, false)
		// Keep the fixture's shorter caller deadline out of this measurement.
		f.ctx = t.Context()
		began := time.Now()
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerFail)
		if deadline.Before(began.Add(runnerProductionGuardLimit)) || deadline.After(time.Now().Add(runnerProductionGuardLimit)) {
			t.Fatalf("Guard deadline %v did not allow %v from startup", deadline, runnerProductionGuardLimit)
		}
	})
}
