package agents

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
	// Serial. This case changes the shared guardCensus setting.
	t.Run("two matching censuses that miss a live member do not prove the group gone", func(t *testing.T) {
		// Serial. This case changes the shared guardCensus setting.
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
		// Serial. This case changes the shared guardKill setting.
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

// TestGuardNoSignalAfterReap covers finding 1 of the third review of the
// macOS guard. Once the supervisor has reaped the leader, the group's number
// is no longer held, and the kernel may hand it to a new group. A signal that
// can deliver must then not go to that number. The supervisor only asks the
// kernel whether the group still exists, and leaves a group that remains
// unproved.
func TestGuardNoSignalAfterReap(t *testing.T) {
	// Serial. This case changes the shared guardKill setting.
	t.Run("a group that remains after the leader is reaped is probed and not signalled", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group, watch := startWatchedZombieGroup(t)
		var mu sync.Mutex
		var afterReap []unix.Signal
		// The kernel refuses as macOS does for a group of zombies, before and
		// after the reap: a member that no census saw keeps the group alive.
		stubGuardKill(t, true, unix.EPERM)
		guardKill = func(_ int, signal unix.Signal) error {
			if _, err := nativeGuardProcess(group.pid); err != nil {
				mu.Lock()
				afterReap = append(afterReap, signal)
				mu.Unlock()
			}
			return unix.EPERM
		}
		err := group.terminateBy(watch, time.Now().Add(600*time.Millisecond))
		if !errors.Is(err, errGuardUnproved) {
			t.Errorf("the teardown answered %v, want the unproved teardown", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(afterReap) == 0 {
			t.Fatal("the teardown did not reap the leader and ask after the group, so the case proved nothing")
		}
		for _, signal := range afterReap {
			if signal != 0 {
				t.Fatalf("the supervisor sent signal %d to the group's number after it reaped the leader", signal)
			}
		}
	})

	// This case covers finding 5. A member that receives the kill can still be
	// live when the call returns, so a delivered signal proves nothing. The
	// case runs the real budget, about five seconds, because it checks the
	// proof file that the supervisor writes for the client.
	t.Run("a group that accepts every signal after the reap stays unproved and writes no proof", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group, watch := startWatchedZombieGroup(t)
		stubGuardKill(t, true, unix.EPERM)
		guardKill = func(int, unix.Signal) error {
			if _, err := nativeGuardProcess(group.pid); err != nil {
				return nil
			}
			return unix.EPERM
		}
		result := superviseGuardProof(t, group, watch, func() {})
		if !errors.Is(result.err, errGuardUnproved) {
			t.Errorf("the client received %v after %v, want the unproved teardown", result.err, result.terminated)
		}
		if result.proof {
			t.Error("a proof was written for a group that still accepted signals")
		}
		if result.terminated > guardCleanupLimit+guardBudgetSlack {
			t.Errorf("the supervisor answered after %v, beyond its budget of %v", result.terminated, guardCleanupLimit)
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
