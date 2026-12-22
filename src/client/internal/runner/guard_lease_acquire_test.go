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

// TestGuardLeaseCanceledAtAcquisition covers finding 3 of the re-review of
// the macOS guard. A context that ends while the lease is being locked must
// not leave the lease held: the helper returns the context's error and lets go
// of the lock, so another descriptor can take it at once.
func TestGuardLeaseCanceledAtAcquisition(t *testing.T) {
	t.Parallel()
	journal := filepath.Join(t.TempDir(), "runner", "start.json")
	lease, err := openGuardLease(journal, true)
	if err != nil {
		t.Fatal("could not open the fixture lease")
	}
	defer lease.Close()
	probe, err := os.OpenFile(journal+".lease", os.O_RDWR, 0)
	if err != nil {
		t.Fatal("could not open a second descriptor of the lease")
	}
	defer probe.Close()
	ctx := &acquisitionContext{probe: probe, done: make(chan struct{})}

	err = lockGuardLease(ctx, lease)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the helper answered %v for a context that ended across the acquisition, want %v", err, context.Canceled)
	}
	if err := unix.Flock(int(probe.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Errorf("a second descriptor could not lock the lease at once: %v", err)
	}
	if !ctx.canceled {
		t.Error("the helper did not ask the context after it locked the lease")
	}
}

// acquisitionContext ends at the first question after the lease was locked.
// It tells that the lease is locked when a second descriptor cannot lock it.
type acquisitionContext struct {
	probe    *os.File
	done     chan struct{}
	canceled bool
}

func (c *acquisitionContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *acquisitionContext) Done() <-chan struct{}       { return c.done }
func (c *acquisitionContext) Value(any) any               { return nil }

func (c *acquisitionContext) Err() error {
	if c.canceled {
		return context.Canceled
	}
	fd := int(c.probe.Fd())
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) == nil {
		_ = unix.Flock(fd, unix.LOCK_UN)
		return nil
	}
	c.canceled = true
	close(c.done)
	return context.Canceled
}
