package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"
)

// TestKilledClientStderrClosesWhileKeeperLives kills a client whose agent runs in a keeper, and
// requires the client's standard error to close while the keeper lives. The keeper outlives its
// client, so it must not hold the client's standard error: a parent that reads the client's output,
// such as this test or a service manager with a pipe, waits until every holder closes it. The
// keeper's log goes to a file of the client's state folder instead (issue 1819).
func TestKilledClientStderrClosesWhileKeeperLives(t *testing.T) {
	// Serial. Cleanup can kill the client and scripted child process groups.
	if runtime.GOOS != "linux" {
		t.Skip("the check reads the keeper's standard error from /proc")
	}
	tools := buildSprint5Tools(t)
	e := newSprint5Env(t, tools)
	dir := sprint5Checkout(t, e.home, "lead")
	start := sprint5Start(t, e.home, 311, dir)
	steps := append([]any{sprint5Fields{"spawn_child": "child-identity"}}, sprint5Initialize()...)
	steps = append(append(steps, sprint5OpenAndPrompt()...), sprint5Fields{"wait_file": "never-released"})
	e.script(t, start.GetId(), steps)

	client := e.client(t)
	leg := e.accept(t)
	leg.welcome(0)
	leg.startup()
	leg.command(start)
	sprint5LiveChild(t, dir)
	keeper := e.kept(t, start.GetId())
	// The fixture's keeper holds a checkpoint of its stop for a client, which the end of the test's
	// keepers does not answer, so this test ends its keeper by itself.
	t.Cleanup(func() { endKilledClientKeeper(t, e, start.GetId()) })

	stderr, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(keeper.KeeperPID), "fd", "2"))
	if want := filepath.Join(e.state, "keepers.log"); err != nil || stderr != want {
		t.Fatalf("the keeper's standard error is %q, want the keepers' log %q", stderr, want)
	}

	if client.cmd.Process.Signal(syscall.SIGKILL) != nil {
		t.Fatal("could not kill the fixture client")
	}
	// The fixture's wait for the client ends only when its standard error closes.
	select {
	case <-client.done:
	case <-time.After(15 * time.Second):
		t.Fatal("the killed client's standard error stayed open")
	}
	leg.end <- connect.NewError(connect.CodeUnavailable, errors.New("the client process ended"))
	if !sprint5IsKeeper(keeper.KeeperPID, tools.helper) {
		t.Fatal("the keeper did not outlive its killed client")
	}
}

// endKilledClientKeeper kills the keeper of a start and waits until the supervisor of its agent's
// group let go of the start's lease, so that the end of the test's keepers finds nothing to end.
func endKilledClientKeeper(t *testing.T, e *sprint5Env, start string) {
	t.Helper()
	e.killKeeper(t, start)
	lease, err := os.OpenFile(filepath.Join(e.state, "runner", sprint5JournalName(start))+".lease", os.O_RDWR, 0)
	if err != nil {
		t.Error("could not open the lease of the start")
		return
	}
	defer lease.Close()
	deadline := time.Now().Add(30 * time.Second)
	for unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		if time.Now().After(deadline) {
			t.Error("the supervisor of the killed keeper's agent kept the start's lease")
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = unix.Flock(int(lease.Fd()), unix.LOCK_UN)
}
