package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestGuardFinalObservationDeadline covers finding 2 of the re-review of the
// macOS guard. The supervisor accepts no observation that ends after its
// cleanup budget, and it stops waiting for a slow observation at the end of
// that budget. The client then receives the unproved teardown within its own
// wait, and no proof is written. Each case runs the real budget, about five
// seconds, because the case is the relation between the supervisor's budget
// and the client's wait.
func TestGuardFinalObservationDeadline(t *testing.T) {
	// Serial. This case changes the shared guardFinalCensusForTest setting.
	t.Run("a final observation that ends after the budget is not accepted", func(t *testing.T) {
		// Serial. This case changes the shared guardFinalCensusForTest setting.
		group := startSignalTestGroup(t, false)
		deadline := time.Now().Add(guardCleanupLimit)
		release := delayFinalObservation(t, func(live bool, err error) (bool, error) {
			// The group stays live for the observations until shortly before
			// the deadline. The next observation finds it gone, but it ends
			// after the deadline.
			if time.Until(deadline) > 150*time.Millisecond {
				return true, nil
			}
			return live, err
		}, deadline.Add(300*time.Millisecond))
		watch, closeWatch, err := watchGuardExit(group.pid)
		if err != nil {
			t.Fatal("could not watch the fixture leader")
		}
		defer closeWatch()
		requireUnprovedWithinBudget(t, superviseGuardProof(t, group, watch, release))
	})

	t.Run("a final observation that outlasts the client's wait ends unproved within the budget", func(t *testing.T) {
		// Serial. This case changes the shared guardFinalCensusForTest setting.
		group := startSignalTestGroup(t, false)
		release := delayFinalObservation(t, func(live bool, err error) (bool, error) {
			return live, err
		}, time.Now().Add(acpCleanupLimit+300*time.Millisecond))
		watch, closeWatch, err := watchGuardExit(group.pid)
		if err != nil {
			t.Fatal("could not watch the fixture leader")
		}
		defer closeWatch()
		requireUnprovedWithinBudget(t, superviseGuardProof(t, group, watch, release))
	})
}

// TestGuardObservationBound checks the bound of one observation directly. No
// observation starts after the deadline, a slow one ends at the deadline, and
// a result that arrives after the deadline is not accepted.
func TestGuardObservationBound(t *testing.T) {
	// Serial. This case changes the process scheduler limit.
	t.Run("no observation starts after the deadline", func(t *testing.T) {
		t.Parallel()
		started := make(chan struct{}, 1)
		_, err := observeGuardBy(time.Now().Add(-time.Millisecond), func() (bool, error) {
			started <- struct{}{}
			return true, nil
		})
		if !errors.Is(err, errGuardDeadline) {
			t.Errorf("the observation answered %v after its deadline, want %v", err, errGuardDeadline)
		}
		select {
		case <-started:
			t.Error("an observation started after its deadline")
		case <-time.After(100 * time.Millisecond):
		}
	})

	t.Run("a slow observation ends at the deadline", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		defer close(release)
		begun := time.Now()
		_, err := observeGuardBy(begun.Add(50*time.Millisecond), func() (bool, error) {
			select {
			case <-release:
			case <-time.After(2 * time.Second):
			}
			return true, nil
		})
		if !errors.Is(err, errGuardDeadline) {
			t.Errorf("a slow observation answered %v, want %v", err, errGuardDeadline)
		}
		if waited := time.Since(begun); waited > 50*time.Millisecond+guardBudgetSlack {
			t.Errorf("the supervisor waited %v for an observation bounded by 50ms", waited)
		}
	})

	// With one processor, the timer of the deadline cannot fire while the
	// observation runs, so its result reaches the waiting supervisor first,
	// as on a host that is too busy to run the supervisor on time.
	t.Run("a result that arrives after the deadline is not accepted", func(t *testing.T) {
		// Serial. This case changes the process scheduler limit.
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
		for range 5 {
			deadline := time.Now().Add(5 * time.Millisecond)
			gone, err := observeGuardBy(deadline, func() (bool, error) {
				for time.Now().Before(deadline.Add(2 * time.Millisecond)) {
				}
				return true, nil
			})
			if gone || !errors.Is(err, errGuardDeadline) {
				t.Fatalf("a result after the deadline was accepted: %v, %v", gone, err)
			}
		}
	})
}

// delayFinalObservation replaces the supervisor's final observation. Each
// observation first asks answer; the first one that answer lets through
// finds the group gone, but returns only at until. The returned function lets
// a waiting observation return at once.
func delayFinalObservation(t *testing.T, answer func(bool, error) (bool, error), until time.Time) func() {
	t.Helper()
	release := make(chan struct{})
	previous := guardFinalCensusForTest
	t.Cleanup(func() { guardFinalCensusForTest = previous })
	guardFinalCensusForTest = func(live bool, err error) (bool, error) {
		live, err = answer(live, err)
		if err != nil || live {
			return live, err
		}
		timer := time.NewTimer(time.Until(until))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-release:
		}
		return false, nil
	}
	var once sync.Once
	stop := func() { once.Do(func() { close(release) }) }
	t.Cleanup(stop)
	return stop
}

type guardProofResult struct {
	err        error
	terminated time.Duration
	proof      bool
}

// superviseGuardProof runs the supervisor's teardown and proof write, as
// superviseGuard does, while a client waits for the answer as long as a stop
// or a description waits. It reports the answer the client received and
// whether a proof was written when the client had its answer. Then it calls
// release and waits for the supervisor to finish.
func superviseGuardProof(t *testing.T, group ownedGuardGroup, watch func() (bool, error), release func()) guardProofResult {
	t.Helper()
	journal := filepath.Join(t.TempDir(), "runner", "start.json")
	lease, err := openGuardLease(journal, true)
	if err != nil {
		t.Fatal("could not open the fixture lease")
	}
	defer lease.Close()
	client, cancel := context.WithTimeout(context.Background(), acpCleanupLimit)
	defer cancel()
	started := time.Now()
	type answer struct {
		err        error
		terminated time.Duration
	}
	done := make(chan answer, 1)
	go func() {
		err := group.terminate(watch)
		result := answer{err: err, terminated: time.Since(started)}
		if err == nil {
			result.err = writeGuardJournal(journal, guardJournal{Phase: guardGuarded, GroupGone: true})
		}
		done <- result
	}()
	var result guardProofResult
	select {
	case got := <-done:
		result.err, result.terminated = got.err, got.terminated
	case <-client.Done():
		result.err, result.terminated = client.Err(), time.Since(started)
	}
	_, statErr := os.Stat(journal)
	result.proof = statErr == nil
	release()
	if errors.Is(result.err, context.DeadlineExceeded) {
		<-done
	}
	return result
}

func requireUnprovedWithinBudget(t *testing.T, result guardProofResult) {
	t.Helper()
	if !errors.Is(result.err, errGuardUnproved) {
		t.Errorf("the client received %v after %v, want the unproved teardown", result.err, result.terminated)
	}
	if result.proof {
		t.Error("a proof was written from an observation that ended after the budget")
	}
	if result.terminated > guardCleanupLimit+guardBudgetSlack {
		t.Errorf("the supervisor answered after %v, beyond its budget of %v", result.terminated, guardCleanupLimit)
	}
}
