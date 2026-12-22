package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// guardLeaseCopyHold is how long the copy in these tests keeps the lock. A forked child kept it about one
// millisecond in a paired run on 2026-11-30; the tests hold it longer, so that a single try always meets it.
const guardLeaseCopyHold = 150 * time.Millisecond

// holdGuardLeaseCopy locks the lease of path, closes the client's own handle and keeps the lock in a
// duplicate of the same open file. A process that another goroutine forks holds such a duplicate of every
// open file until it runs its program. The copy lets go after hold, or at the end of the test when hold is zero.
func holdGuardLeaseCopy(t *testing.T, path string, hold time.Duration) {
	t.Helper()
	lease, err := openGuardLease(path, true)
	if err != nil {
		t.Fatal("could not open the fixture lease")
	}
	if unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		t.Fatal("could not lock the fixture lease")
	}
	copied, err := unix.Dup(int(lease.Fd()))
	if err != nil {
		t.Fatal("could not copy the fixture lease")
	}
	if lease.Close() != nil {
		t.Fatal("could not close the client's handle of the fixture lease")
	}
	release := func() { _ = unix.Close(copied) }
	if hold == 0 {
		t.Cleanup(release)
		return
	}
	timer := time.AfterFunc(hold, release)
	t.Cleanup(func() {
		if timer.Stop() {
			release()
		}
	})
}

// TestGuardLeaseOutlivedByForkedCopy covers issue 1823. A start failed at random with the reason other
// when a process forked at the wrong moment still held the lock of the start's lease.
// Serial: each case forks a copy that holds a lease for a measured time; under parallel load the copy
// outlives the production wait, which is the failure this test exists to catch.
func TestGuardLeaseOutlivedByForkedCopy(t *testing.T) {
	t.Run("StartWaitsForTheCopy", func(t *testing.T) {
		dir := t.TempDir()
		checkout, err := os.Open(dir)
		if err != nil {
			t.Fatal("could not open the fixture checkout")
		}
		defer checkout.Close()
		journal := filepath.Join(dir, "runner", "start.json")
		holdGuardLeaseCopy(t, journal, guardLeaseCopyHold)
		adapter := filepath.Join(dir, "absent-adapter")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// The helper does not exist, so a start that gets past the lease and the journal fails to spawn it.
		process, err := startGuard(ctx, guardSpec{
			Helper: filepath.Join(dir, "absent-helper"), Directory: checkout, JournalPath: journal,
			Env:    []string{"PATH=/usr/bin:/bin"},
			Launch: adapterLaunch{Program: adapter, Members: map[string][32]byte{adapter: {}}},
		})
		if process != nil {
			t.Fatal("the fixture start produced a process")
		}
		if errors.Is(err, errGuardJournal) || !errors.Is(err, errGuardStart) {
			t.Fatalf("the start ended with %v while a short-lived copy held its lease, want the spawn refusal", err)
		}
	})

	t.Run("SaveWaitsForTheCopy", func(t *testing.T) {
		r := &Runner{dir: filepath.Join(t.TempDir(), "runner")}
		record := guardJournal{AgentID: "agent", StartID: "start", RunID: "run", Phase: guardPendingLaunch,
			CheckoutPath: "/checkout", Device: 1, Inode: 1}
		holdGuardLeaseCopy(t, r.journalPath(record.StartID), guardLeaseCopyHold)
		if err := r.saveJournal(record); err != nil {
			t.Fatalf("the journal save ended with %v while a short-lived copy held its lease", err)
		}
		if saved, err := readGuardJournal(r.journalPath(record.StartID)); err != nil || saved.StartID != record.StartID ||
			saved.Phase != record.Phase || saved.CheckoutPath != record.CheckoutPath {
			t.Fatal("the journal save did not write its record")
		}
	})

	t.Run("HolderThatStaysKeepsTheLease", func(t *testing.T) {
		journal := filepath.Join(t.TempDir(), "runner", "start.json")
		holdGuardLeaseCopy(t, journal, 0)
		lease, err := openGuardLease(journal, false)
		if err != nil {
			t.Fatal("could not open the held fixture lease")
		}
		defer lease.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 4*guardLeaseCopyHold)
		defer cancel()
		if lockGuardLease(ctx, lease) == nil {
			t.Fatal("the lease was locked while another holder kept its lock")
		}
		if ctx.Err() == nil {
			t.Fatal("the lock gave up before its deadline")
		}
	})
}
