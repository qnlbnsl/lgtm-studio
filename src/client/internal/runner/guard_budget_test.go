package runner

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// guardBudgetSlack allows for one census and one poll interval past a deadline.
const guardBudgetSlack = 500 * time.Millisecond

// TestGuardCleanupBudget covers finding 2 of the review of the macOS guard.
// One budget covers the signal retries, the grace and the final census, and
// the client still waits for the proof to be written. Each case runs the real
// budget, about five seconds, because the case is the relation between the
// supervisor's budget and the client's wait.
func TestGuardCleanupBudget(t *testing.T) {
	// Serial. This case changes the shared guardKill setting.
	t.Run("a refusal that clears near the end of the budget gives the client the proof", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, false)
		clearAt := time.Now().Add(guardCleanupLimit - 500*time.Millisecond)
		// The kernel refuses every signal without delivering it until clearAt.
		// Then the group dies, and the refusal is the one macOS gives for a group
		// of zombies.
		var once sync.Once
		stubGuardKill(t, true, unix.EPERM)
		guardKill = func(pid int, _ unix.Signal) error {
			if !time.Now().Before(clearAt) {
				once.Do(func() { _ = unix.Kill(pid, unix.SIGKILL) })
				// macOS answers no such process once the group has no member.
				if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
					return unix.ESRCH
				}
			}
			return unix.EPERM
		}
		watch, closeWatch, err := watchGuardExit(group.pid)
		if err != nil {
			t.Fatal("could not watch the fixture leader")
		}
		defer closeWatch()
		result := superviseGuardCleanup(t, group, watch)
		if result.err != nil {
			t.Fatalf("the client received %v, want the proof", result.err)
		}
		if result.terminated > guardCleanupLimit+guardBudgetSlack {
			t.Errorf("the supervisor proved exit after %v, beyond its budget of %v", result.terminated, guardCleanupLimit)
		}
	})

	t.Run("a refusal that outlasts the budget ends unproved within it", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, false)
		started := time.Now()
		// The kernel refuses the polite signal for a while and then accepts it,
		// as a member that ignores it would. It refuses the kill until clearAt,
		// beyond the supervisor's budget and the client's wait. Budgets of
		// their own for each signal would end the kill's refusal only after the
		// client stopped waiting, and then prove the exit too late.
		termAt := started.Add(guardKillLimit / 2)
		clearAt := started.Add(acpCleanupLimit + 400*time.Millisecond)
		var once sync.Once
		stubGuardKill(t, true, unix.EPERM)
		guardKill = func(pid int, signal unix.Signal) error {
			now := time.Now()
			switch {
			case signal == unix.SIGTERM && now.Before(termAt), signal == unix.SIGKILL && now.Before(clearAt):
				return unix.EPERM
			case signal == unix.SIGKILL:
				once.Do(func() { _ = unix.Kill(pid, unix.SIGKILL) })
			}
			return nil
		}
		watch, closeWatch, err := watchGuardExit(group.pid)
		if err != nil {
			t.Fatal("could not watch the fixture leader")
		}
		defer closeWatch()
		result := superviseGuardCleanup(t, group, watch)
		if !errors.Is(result.err, errGuardUnproved) {
			t.Fatalf("the client received %v, want the unproved teardown", result.err)
		}
		if result.terminated > guardCleanupLimit+guardBudgetSlack {
			t.Errorf("the supervisor answered after %v, beyond its budget of %v", result.terminated, guardCleanupLimit)
		}
	})
}

type guardCleanupResult struct {
	err        error
	terminated time.Duration
}

// superviseGuardCleanup runs the supervisor's teardown and proof write, as
// superviseGuard does, while a client waits for the answer as long as a stop or
// a description waits. A proof that arrives after the client's wait fails the
// case.
func superviseGuardCleanup(t *testing.T, group ownedGuardGroup, watch func() (bool, error)) guardCleanupResult {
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
	done := make(chan guardCleanupResult, 1)
	go func() {
		err := group.terminate(watch)
		result := guardCleanupResult{err: err, terminated: time.Since(started)}
		if err == nil {
			record := guardJournal{Phase: guardGuarded, GroupGone: true}
			result.err = writeGuardJournal(journal, record)
		}
		done <- result
	}()
	select {
	case result := <-done:
		return result
	case <-client.Done():
		result := <-done
		t.Fatalf("the client stopped waiting after %v; the supervisor answered %v after %v",
			acpCleanupLimit, result.err, result.terminated)
		return result
	}
}
