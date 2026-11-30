package runner

import (
	"errors"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestGuardProofFromKernel covers finding 1 of the re-review of the macOS
// guard. A census lists the members of a group first and reads each one
// afterwards, so a member that forks its successor and is reaped during the
// census leaves the successor out. Two such censuses can agree and still miss
// a live member. The proof that a group is gone is therefore the kernel's own
// answer that it found no member at all.
func TestGuardProofFromKernel(t *testing.T) {
	t.Run("two matching censuses that miss a live member do not prove the group gone", func(t *testing.T) {
		group, watch := startWatchedZombieGroup(t)
		// The kernel refuses every signal as macOS does for a group whose
		// collected members exited, and never answers that the group is empty:
		// a successor that each census missed still belongs to it.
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
		leader := guardMember{pid: group.pid, start: 1, exited: true}
		successor := guardMember{pid: group.pid + 1, start: 2}
		// Until the final sweep, every census sees the live successor. The
		// first two censuses of the final sweep list the exited leader alone,
		// and match. The next census sees the successor again.
		sweepCensus := 0
		census := stubGuardCensus(t, func(int) []guardMember {
			mu.Lock()
			defer mu.Unlock()
			if !killed {
				return []guardMember{leader, successor}
			}
			sweepCensus++
			if sweepCensus <= 2 {
				return []guardMember{leader}
			}
			return []guardMember{leader, successor}
		})
		err := group.terminateBy(watch, time.Now().Add(600*time.Millisecond))
		if err == nil {
			t.Fatal("the teardown was proved from two matching censuses that missed a live member")
		}
		if !errors.Is(err, errGuardUnproved) {
			t.Errorf("the teardown answered %v, want the unproved teardown", err)
		}
		if census.count() == 0 {
			t.Error("the teardown took no census, so the case proved nothing")
		}
	})

	t.Run("a group that the kernel reports empty is proved gone after refused sweeps", func(t *testing.T) {
		group, watch := startWatchedZombieGroup(t)
		// The kernel refuses as macOS does while the group holds only zombies,
		// and answers no such process once the group has no member at all.
		stubGuardKill(t, true, unix.EPERM)
		guardKill = func(pid int, _ unix.Signal) error {
			if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
				return unix.ESRCH
			}
			return unix.EPERM
		}
		if err := group.terminateBy(watch, time.Now().Add(2*time.Second)); err != nil {
			t.Fatalf("the teardown answered %v, want the proof", err)
		}
		if err := unix.Kill(-group.pid, 0); !errors.Is(err, unix.ESRCH) {
			t.Errorf("the group still answers %v after the proof", err)
		}
	})
}

// startWatchedZombieGroup starts a child of the test as the leader of its own
// group, watches its exit and then kills it, and leaves it unreaped. The watch
// starts before the leader exits, as the supervisor's does: macOS refuses to
// watch a process that has already exited.
func startWatchedZombieGroup(t *testing.T) (ownedGuardGroup, func() (bool, error)) {
	t.Helper()
	group := startSignalTestGroup(t, false)
	watch, closeWatch, err := watchGuardExit(group.pid)
	if err != nil {
		t.Fatal("could not watch the fixture leader")
	}
	t.Cleanup(closeWatch)
	if err := unix.Kill(group.pid, unix.SIGKILL); err != nil {
		t.Fatal("could not kill the fixture leader")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		process, err := nativeGuardProcess(group.pid)
		if err == nil && process.exited {
			return group, watch
		}
		if time.Now().After(deadline) {
			t.Fatal("the fixture leader did not become a zombie")
		}
		time.Sleep(time.Millisecond)
	}
}
