package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// guardLeaseStartupLimit is the startup limit of the cases below. It only has
// to be long enough for a start to reach its lease.
const guardLeaseStartupLimit = 200 * time.Millisecond

// TestGuardLeaseDeadline covers finding 4 of the review of the lease retry. A
// lease's lock is never taken after the deadline, and a startup that runs out
// of time while a copy holds its lease reports the time-out.
func TestGuardLeaseDeadline(t *testing.T) {
	t.Parallel()
	t.Run("a free lease is not taken after the deadline", func(t *testing.T) {
		t.Parallel()
		journal := filepath.Join(t.TempDir(), "runner", "start.json")
		lease, err := openGuardLease(journal, true)
		if err != nil {
			t.Fatal("could not open the fixture lease")
		}
		defer lease.Close()
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		if err := lockGuardLease(ctx, lease); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("the lock of a free lease after the deadline ended with %v, want the deadline", err)
		}
		other, err := openGuardLease(journal, false)
		if err != nil {
			t.Fatal("could not open the fixture lease a second time")
		}
		defer other.Close()
		if unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
			t.Fatal("the lease stayed locked after a lock attempt that ended at its deadline")
		}
	})

	t.Run("a holder that outlives the startup deadline reports the time-out", func(t *testing.T) {
		t.Parallel()
		start := newLeaseDeadlineStart(t)
		holdGuardLeaseCopy(t, start.spec.JournalPath, 0)
		start.spec.StartupLimit = guardLeaseStartupLimit
		start.requireTimedOut(t, context.Background())
	})

	t.Run("a holder that lets go at the deadline reports the time-out", func(t *testing.T) {
		t.Parallel()
		start := newLeaseDeadlineStart(t)
		ctx, cancel := context.WithTimeout(context.Background(), guardLeaseStartupLimit)
		defer cancel()
		release := holdGuardLeaseUntil(t, start.spec.JournalPath)
		stop := context.AfterFunc(ctx, release)
		defer stop()
		start.requireTimedOut(t, ctx)
	})
}

type leaseDeadlineStart struct {
	spec guardSpec
}

func newLeaseDeadlineStart(t *testing.T) leaseDeadlineStart {
	t.Helper()
	dir := t.TempDir()
	checkout, err := os.Open(dir)
	if err != nil {
		t.Fatal("could not open the fixture checkout")
	}
	t.Cleanup(func() { _ = checkout.Close() })
	adapter := filepath.Join(dir, "absent-adapter")
	return leaseDeadlineStart{spec: guardSpec{
		Helper: filepath.Join(dir, "absent-helper"), Directory: checkout,
		JournalPath: filepath.Join(dir, "runner", "start.json"), Env: []string{"PATH=/usr/bin:/bin"},
		Launch: adapterLaunch{Program: adapter, Members: map[string][32]byte{adapter: {}}},
	}}
}

// requireTimedOut starts the guard and requires the time-out as its error and
// its reported reason, with no journal prepared.
func (s leaseDeadlineStart) requireTimedOut(t *testing.T, ctx context.Context) {
	t.Helper()
	process, err := startGuard(ctx, s.spec)
	if process != nil {
		t.Fatal("the fixture start produced a process")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the start ended with %v while its lease stayed busy until the deadline, want the deadline", err)
	}
	if reason := startupReason(err); reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT {
		t.Errorf("the start reported %v, want the start time-out", reason)
	}
	if _, err := os.Lstat(s.spec.JournalPath); !errors.Is(err, os.ErrNotExist) {
		t.Error("the start prepared its journal after its deadline")
	}
}

// holdGuardLeaseUntil locks the lease of path in a duplicate of the open file,
// as a forked copy holds it, and returns the function that lets it go.
func holdGuardLeaseUntil(t *testing.T, path string) func() {
	t.Helper()
	lease, err := openGuardLease(path, true)
	if err != nil {
		t.Fatal("could not open the fixture lease")
	}
	if unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		t.Fatal("could not lock the fixture lease")
	}
	copied, err := unix.Dup(int(lease.Fd()))
	if err != nil || lease.Close() != nil {
		t.Fatal("could not keep the fixture lease in a copy")
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = unix.Close(copied) }) }
	t.Cleanup(release)
	return release
}
