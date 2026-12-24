package agents

import (
	"bufio"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestGuardCensusGap covers finding 1 of the review of the macOS guard. A
// census lists the members of a group first and reads their states afterwards,
// so it can miss a child that a member forks just before it exits. A refused
// signal and the final proof count the group as gone only when two censuses in
// a row list the same exited members.
func TestGuardCensusGap(t *testing.T) {
	// Serial. This case changes the shared guardCensus setting.
	t.Run("a refusal while a forked child is not yet listed does not count as gone", func(t *testing.T) {
		// Serial. This case changes the shared guardCensus setting.
		group := startSignalTestGroup(t, false)
		stubGuardKill(t, true, unix.EPERM)
		leader := guardMember{pid: group.pid, start: 1, exited: true}
		child := guardMember{pid: group.pid + 1, start: 2}
		// The first census lists the leader before its child is visible and
		// reads the leader after it exited. Every later census sees the child.
		census := stubGuardCensus(t, func(call int) []guardMember {
			if call == 1 {
				return []guardMember{leader}
			}
			return []guardMember{leader, child}
		})
		if err := group.signalBy(unix.SIGKILL, time.Now().Add(300*time.Millisecond)); !errors.Is(err, errGuardUnproved) {
			t.Error("a refused signal counted as gone from a census that had not listed a forked child")
		}
		if census.count() < 2 {
			t.Error("the decision did not take a second census")
		}
	})

	t.Run("a refusal counts as gone once two censuses agree", func(t *testing.T) {
		// Serial. This case changes the shared guardCensus setting.
		group := startSignalTestGroup(t, false)
		stubGuardKill(t, true, unix.EPERM)
		leader := guardMember{pid: group.pid, start: 1, exited: true}
		child := guardMember{pid: group.pid + 1, start: 2}
		stubGuardCensus(t, func(call int) []guardMember {
			switch {
			case call == 1:
				return []guardMember{leader}
			case call < 5:
				return []guardMember{leader, child}
			default:
				exited := child
				exited.exited = true
				return []guardMember{leader, exited}
			}
		})
		if err := group.signalBy(unix.SIGKILL, time.Now().Add(2*time.Second)); err != nil {
			t.Error("a refused signal did not count as gone after the forked child exited and two censuses agreed")
		}
	})

	t.Run("a fork and exit during the final census does not prove the group gone", func(t *testing.T) {
		// Serial. This case changes the shared guardCensus setting.
		group := startSignalTestGroup(t, false)
		stubGuardKill(t, true, unix.EPERM)
		leader := guardMember{pid: group.pid, start: 1, exited: true}
		// Between any two censuses a member forks a child that exits again, so
		// the second list always holds a member that the first did not.
		stubGuardCensus(t, func(call int) []guardMember {
			if call%2 == 1 {
				return []guardMember{leader}
			}
			return []guardMember{leader, {pid: group.pid + call, start: uint64(call), exited: true}}
		})
		exited := func() (bool, error) { return true, nil }
		if err := group.terminateBy(exited, time.Now().Add(400*time.Millisecond)); !errors.Is(err, errGuardUnproved) {
			t.Error("the final census proved a group gone while its members changed between two censuses")
		}
	})

	t.Run("an exited leader with a live member stays unproved during a refusal", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group, member, watch := startForkedMemberGroup(t)
		stubGuardKill(t, true, unix.EPERM)
		if err := group.signalBy(unix.SIGKILL, time.Now().Add(300*time.Millisecond)); !errors.Is(err, errGuardUnproved) {
			t.Error("a refused signal counted as gone while a member of the exited leader's group lives")
		}
		if err := group.terminateBy(watch, time.Now().Add(500*time.Millisecond)); !errors.Is(err, errGuardUnproved) {
			t.Error("the teardown was proved while a member of the exited leader's group lives")
		}
		if process, err := nativeGuardProcess(member); err != nil || process.exited {
			t.Fatal("the separate member of the fixture group did not stay alive, so the case proved nothing")
		}
	})

	t.Run("a group that forks during the final sweep is proved gone only when nothing lives", func(t *testing.T) {
		// Serial. This case kills a forking group while checking the host process table.
		group := startForkingGroup(t)
		watch, closeWatch, err := watchGuardExit(group.pid)
		if err != nil {
			t.Fatal("could not watch the forking leader")
		}
		defer closeWatch()
		if err := group.terminate(watch); err != nil {
			t.Fatal("the teardown of a forking group was not proved")
		}
		for range 10 {
			if live, err := guardGroupHasLiveMembers(group.pid); err != nil || live {
				t.Fatal("a member of the forking group lived after the teardown was proved")
			}
			time.Sleep(guardPollInterval)
		}
	})

	t.Run("a group that forks during a refused final sweep stays unproved", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startForkingGroup(t)
		stubGuardKill(t, true, unix.EPERM)
		exited := func() (bool, error) { return true, nil }
		if err := group.terminateBy(exited, time.Now().Add(400*time.Millisecond)); !errors.Is(err, errGuardUnproved) {
			t.Error("the teardown was proved while the forking group refused every signal")
		}
	})
}

type guardCensusStub struct {
	mu    sync.Mutex
	calls int
}

func (s *guardCensusStub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// stubGuardCensus answers every census with the members for its call number, from one.
func stubGuardCensus(t *testing.T, members func(call int) []guardMember) *guardCensusStub {
	t.Helper()
	stub := &guardCensusStub{}
	census := guardCensus
	t.Cleanup(func() { guardCensus = census })
	guardCensus = func(int) ([]guardMember, error) {
		stub.mu.Lock()
		stub.calls++
		call := stub.calls
		stub.mu.Unlock()
		return members(call), nil
	}
	return stub
}

// startForkedMemberGroup starts a shell as the leader of its own group. The
// shell starts a separate member and exits, and stays an unreaped zombie
// until the test ends. It returns the supervisor's authority over the group,
// the separate member's process identifier and the watch of the leader's exit.
// The watch starts before the leader exits, as the supervisor's does: macOS
// refuses to watch a process that has already exited.
func startForkedMemberGroup(t *testing.T) (ownedGuardGroup, int, func() (bool, error)) {
	t.Helper()
	cmd := exec.Command("sh", "-c", "sleep 30 & echo $!; read line")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("could not open the input of the fixture leader")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("could not open the output of the fixture leader")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal("could not start the fixture leader")
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = unix.Kill(-pid, unix.SIGKILL)
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	member, convErr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || convErr != nil || member <= 1 {
		t.Fatal("the fixture leader did not name its separate member")
	}
	group, _, err := ownGuardGroup(pid)
	if err != nil {
		t.Fatal("the fixture leader was not owned as a guard group")
	}
	watch, closeWatch, err := watchGuardExit(pid)
	if err != nil {
		t.Fatal("could not watch the fixture leader")
	}
	t.Cleanup(closeWatch)
	if stdin.Close() != nil {
		t.Fatal("could not let the fixture leader exit")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		process, err := nativeGuardProcess(pid)
		if err == nil && process.exited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fixture leader did not become a zombie")
		}
		time.Sleep(time.Millisecond)
	}
	if process, err := nativeGuardProcess(member); err != nil || process.exited || process.group != pid {
		t.Fatal("the separate member was not alive in the fixture group")
	}
	return group, member, watch
}

// startForkingGroup starts a shell as the leader of its own group that forks
// short-lived children every few milliseconds until it is killed.
func startForkingGroup(t *testing.T) ownedGuardGroup {
	t.Helper()
	cmd := exec.Command("sh", "-c", "while :; do sleep 0.2 & sleep 0.01; done")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal("could not start the forking fixture leader")
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = unix.Kill(-pid, unix.SIGKILL)
		_ = cmd.Wait()
	})
	group, _, err := ownGuardGroup(pid)
	if err != nil {
		t.Fatal("the forking fixture leader was not owned as a guard group")
	}
	// Wait until the group holds more than its leader, so the sweep meets forks.
	deadline := time.Now().Add(5 * time.Second)
	for {
		members, err := nativeGuardCensus(pid)
		if err == nil && len(members) > 1 {
			return group
		}
		if time.Now().After(deadline) {
			t.Fatal("the forking fixture leader did not fork")
		}
		time.Sleep(time.Millisecond)
	}
}
