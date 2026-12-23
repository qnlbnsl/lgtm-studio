package agents

import (
	"errors"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestGuardAbandonedObservationActsNoMore covers finding 4 of the third review
// of the macOS guard. The supervisor stops waiting for an observation at the
// deadline and answers unproved. The observation that it abandoned must not
// signal or reap afterwards. Here the census before the reap blocks past the
// deadline and is released after the teardown returned, and the leader must
// still be an unreaped zombie afterwards.
func TestGuardAbandonedObservationActsNoMore(t *testing.T) {
	// Serial. This case changes the shared guardCensus setting.
	group, watch := startWatchedZombieGroup(t)
	var mu sync.Mutex
	killed := false
	stubGuardKill(t, true, unix.EPERM)
	guardKill = func(_ int, signal unix.Signal) error {
		if signal == unix.SIGKILL {
			mu.Lock()
			killed = true
			mu.Unlock()
		}
		return unix.EPERM
	}
	release := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(release) }) }
	t.Cleanup(stop)
	blocked := make(chan struct{}, 1)
	leader := guardMember{pid: group.pid, start: 1, exited: true}
	// Censuses before the kill sweep answer at once. The census of the kill
	// sweep, which decides the reap, blocks until the test releases it.
	stubGuardCensus(t, func(int) []guardMember {
		mu.Lock()
		sweep := killed
		mu.Unlock()
		if sweep {
			select {
			case blocked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		}
		return []guardMember{leader}
	})
	err := group.terminateBy(watch, time.Now().Add(300*time.Millisecond))
	if !errors.Is(err, errGuardUnproved) {
		t.Fatalf("the teardown answered %v, want the unproved teardown", err)
	}
	select {
	case <-blocked:
	default:
		t.Fatal("the census of the kill sweep never ran, so the case proved nothing")
	}
	stop()
	// The abandoned observation, once released, would reap the leader within
	// microseconds. Watch the leader for a while to see that it does not.
	until := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(until) {
		process, err := nativeGuardProcess(group.pid)
		if err != nil || !process.exited {
			t.Fatal("the abandoned observation reaped the leader after the teardown returned")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
