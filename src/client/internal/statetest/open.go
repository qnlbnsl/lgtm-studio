// Package statetest opens private client fixtures during parallel tests.
package statetest

import (
	"errors"
	"flag"
	"os"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	boltErrors "go.etcd.io/bbolt/errors"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// Folder opens or reopens a private state folder.
func Folder(t *testing.T, dir string) (*state.Folder, error) {
	return retry(t, state.ErrFolderLocked, func() (*state.Folder, error) { return state.Open(dir) })
}

// CloseFolder hands the folder to an unmodified application or executable.
// Confirm the last duplicated descriptor is gone before startup. An explicit
// unlock on this probe releases even copies inherited during the probe itself.
func CloseFolder(t *testing.T, folder *state.Folder) error {
	if err := folder.Close(); err != nil {
		return err
	}
	lock, err := platform.Open(folder.Paths().Lock, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	_, err = retry(t, platform.ErrLocked, func() (struct{}, error) {
		return struct{}{}, platform.Lock(lock)
	})
	if err == nil {
		err = platform.Unlock(lock)
	}
	return errors.Join(err, lock.Close())
}

// Store accepts either link.OpenStore or link.CreateStore. Importing link here
// would introduce a cycle in the package's own tests.
func Store[S, O any](t *testing.T, open func(*state.Folder, O) (*S, error), folder *state.Folder, opts O) (*S, error) {
	return retry(t, state.ErrStoreOpen, func() (*S, error) { return open(folder, opts) })
}

// Bolt opens the underlying database for fixture edits and inspection.
func Bolt(t *testing.T, path string, opts bolt.Options) (*bolt.DB, error) {
	opts.Timeout = 100 * time.Millisecond
	return retry(t, boltErrors.ErrTimeout, func() (*bolt.DB, error) { return bolt.Open(path, 0o600, &opts) })
}

// A fork can retain a lock descriptor until exec, even after the owning
// fixture has closed it. Never retry a different error or an entire operation.
func retry[T any](t *testing.T, busy error, open func() (T, error)) (T, error) {
	value, err := open()
	if !errors.Is(err, busy) {
		return value, err
	}
	// Reacquisition is also checked during cleanup, after t.Context ends.
	t.Helper()
	t.Logf("waiting for the fixture lock after %v", err)
	wait := <-backoffs
	defer close(wait.stop)
	for range wait.next {
		value, err = open()
		if !errors.Is(err, busy) {
			break
		}
	}
	return value, err
}

// A synctest clock can advance seconds before a fork gets scheduled. Create
// the timer and its channels outside the bubble so retries use real time.
// T.Deadline panics inside a bubble. Counting the package timeout from init
// gives a conservative deadline, slightly before the test alarm starts.
type backoff struct {
	next chan struct{}
	stop chan struct{}
}

var backoffs = make(chan backoff)

func init() {
	start := time.Now()
	go func() {
		for {
			wait := backoff{make(chan struct{}), make(chan struct{})}
			backoffs <- wait
			go wait.run(start)
		}
	}()
}

func (b backoff) run(start time.Time) {
	defer close(b.next)
	budget := 5 * time.Second
	if timeout := flag.Lookup("test.timeout").Value.(flag.Getter).Get().(time.Duration); timeout > 0 {
		budget = min(budget, time.Until(start.Add(timeout))/2)
	}
	end := time.NewTimer(budget)
	defer end.Stop()
	for delay := time.Millisecond; ; delay = min(2*delay, 50*time.Millisecond) {
		select {
		case <-end.C:
			return
		case <-b.stop:
			return
		case <-time.After(delay):
		}
		select {
		case <-end.C:
			return
		case <-b.stop:
			return
		case b.next <- struct{}{}:
		}
	}
}
