package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// keeperCPU returns the processor time that a process used so far, from ps, which reads it the same
// way on Linux and on macOS.
func keeperCPU(t *testing.T, pid int) time.Duration {
	t.Helper()
	out, err := exec.Command("ps", "-o", "time=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return -1
	}
	// Linux prints [[dd-]hh:]mm:ss and macOS prints [hh:]mm:ss.cc.
	text := strings.TrimSpace(string(out))
	var days float64
	if before, after, found := strings.Cut(text, "-"); found {
		days, err = strconv.ParseFloat(before, 64)
		if err != nil {
			t.Fatalf("ps printed a processor time of %q", text)
		}
		text = after
	}
	total := days * 24 * 3600
	for _, part := range strings.Split(text, ":") {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil {
			t.Fatalf("ps printed a processor time of %q", text)
		}
		total = total*60 + value
	}
	return time.Duration(total * float64(time.Second))
}

// keepAlone starts the fixture's agent in a keeper, ends the client and removes the test's state
// folder, as the end of a test that leaves its keeper does. The keeper then has no client and no
// state to write the agent's end into. It returns the keeper's record and the agent's group.
func keepAlone(t *testing.T, f *keeperFixture) (guardJournal, int) {
	t.Helper()
	first, cancelFirst := f.open(t, "client-run-one")
	defer cancelFirst()
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	record := f.record(t, first)
	if !keeperAlive(record) {
		t.Fatal("the start has no living keeper")
	}
	inner, err := readGuardJournal(filepath.Join(record.KeeperDir, "runner", filepath.Base(first.journalPath(runnerStart))))
	if err != nil || inner.GroupID <= 1 {
		t.Fatal("the keeper's journal names no group of the agent")
	}
	// The fixture's own cleanup reads the state folder, which this test removes. A keeper or an
	// agent that outlives the test is killed here instead, so a failure leaves no process behind.
	t.Cleanup(func() {
		if keeperAlive(record) {
			_ = unix.Kill(record.KeeperPID, unix.SIGKILL)
		}
		_ = unix.Kill(-inner.GroupID, unix.SIGKILL)
	})
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the client did not end: %v", err)
	}
	if err := os.RemoveAll(f.root); err != nil {
		t.Fatal("could not remove the test's state folder")
	}
	return record, inner.GroupID
}

// waitKeeperEnd waits until the keeper's process is gone and checks that it waited without a busy
// loop. A keeper that spins uses about as much processor time as wall time. The agent's group must
// be gone soon after: the guard ends it when its keeper is gone.
func waitKeeperEnd(t *testing.T, record guardJournal, group int, limit time.Duration) {
	t.Helper()
	began, used := time.Now(), keeperCPU(t, record.KeeperPID)
	deadline := began.Add(limit)
	for keeperAlive(record) && time.Now().Before(deadline) {
		if now := keeperCPU(t, record.KeeperPID); used >= 0 && now >= 0 {
			if wall := time.Since(began); wall > 2*time.Second && now-used > wall/2 {
				t.Fatalf("the keeper used %s of processor time in %s of waiting", now-used, wall.Round(time.Millisecond))
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if keeperAlive(record) {
		t.Fatalf("the keeper still runs %s after it had no client and no agent", limit)
	}
	deadline = time.Now().Add(acpCleanupLimit)
	for unix.Kill(-group, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(guardPollInterval)
	}
	if unix.Kill(-group, 0) == nil {
		t.Fatal("the agent's group outlived its keeper")
	}
}

// A keeper whose client stays away for its whole wait ends its agent, and then ends itself within a
// bounded time, even when the agent's end cannot be recorded. It waits without a busy loop. Issue
// 1863: such keepers outlived their tests by hours at a fifth of a core each. The test takes about
// fifteen seconds, because the keeper's bound covers a normal stop of its agent.
func TestKeeperWithoutClientEndsWithoutSpinning(t *testing.T) {
	// Serial. Cleanup signals the whole process group recorded before removing the keeper state.
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay"))
	f.clientWait = time.Second
	record, group := keepAlone(t, f)
	waitKeeperEnd(t, record, group, f.clientWait+keeperSelfEndLimit+acpCleanupLimit+3*time.Second)
}

// SIGTERM ends a keeper within a bounded time, even when the agent's end cannot be recorded. Issue
// 1863: SIGTERM only asked for the agent's stop, and the keeper then waited for an end that never
// came.
func TestKeeperEndsOnSIGTERM(t *testing.T) {
	// Serial. Cleanup signals the whole process group recorded before removing the keeper state.
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay"))
	record, group := keepAlone(t, f)
	if unix.Kill(record.KeeperPID, unix.SIGTERM) != nil {
		t.Fatal("could not send SIGTERM to the keeper")
	}
	waitKeeperEnd(t, record, group, keeperSelfEndLimit+acpCleanupLimit+3*time.Second)
}

// The removal of the client also ends a keeper whose agent ended while no client was attached. Such
// a keeper holds the end for the next client and lets go of the lease, and end-agents skipped it,
// so it outlived the removal, and every test that used end-agents as its cleanup, by an hour.
func TestKeeperEndAgentsEndsKeeperHoldingAnEnd(t *testing.T) {
	t.Parallel()
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).mark("first-read").wait("go"))
	first, cancelFirst := f.open(t, "client-run-one")
	defer cancelFirst()
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	record := f.record(t, first)
	path := first.journalPath(runnerStart)
	t.Cleanup(func() {
		if keeperAlive(record) {
			_ = unix.Kill(record.KeeperPID, unix.SIGKILL)
		}
	})
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the client did not end: %v", err)
	}
	// The agent ends while no client is attached.
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	if !guardFixtureWait(f.ctx, func() bool {
		held, err := keeperLeaseHeld(path)
		return err == nil && !held
	}) {
		t.Fatal("the keeper did not let go of the lease after its agent ended")
	}
	if !keeperAlive(record) {
		t.Fatal("the keeper did not keep the end for the next client")
	}

	if EndAgentsMain(f.root) != 0 {
		t.Fatal("end-agents did not end the keeper")
	}
	if keeperAlive(record) {
		t.Fatal("the keeper still runs after end-agents")
	}
}
