package agents

import (
	"context"
	"errors"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// TestSprint9GuardClientGroupKill checks item C9-2 (issue 1804) with real processes. A kill of
// the runner's whole process group leaves the supervisor, which ends the agent's group and writes
// the proof. When every process dies at once, the next runner proves the group gone by counting.
// When only the supervisor and the runner die, the next runner names the agent that still runs.
//
// Each case starts a real runner, supervisor, guard, adapter and child from this binary, and
// waits for real process exits, so it takes a few seconds.
func TestSprint9GuardClientGroupKill(t *testing.T) {
	// Serial. Each case kills whole process groups and checks the host process table for survivors.
	kill := func(t *testing.T, target int) {
		t.Helper()
		if err := unix.Kill(target, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
			t.Fatalf("kill %d: %v", target, err)
		}
	}
	start := func(t *testing.T) (guardFixture, guardFixtureRecord, int, int, int) {
		t.Helper()
		fixture := newGuardFixture(t)
		client := fixture.startRunner(t)
		fixture.awaitStartup(t)
		record := fixture.guardedRecord(t)
		adapter, child := fixture.requireGroup(t, record, client)
		own, err := unix.Getpgid(client)
		if err != nil || own != client || own == unix.Getpgrp() {
			t.Fatal("the fixture runner must lead a process group of its own")
		}
		supervisor, err := unix.Getpgid(record.SupervisorPID)
		if err != nil || supervisor != record.SupervisorPID {
			t.Fatal("the supervisor must lead a process group of its own, not the runner's")
		}
		return fixture, record, client, adapter, child
	}
	recovered := func(t *testing.T, fixture guardFixture) error {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()
		var err error
		// A leader that its supervisor did not reap is reaped by the system shortly after.
		guardFixtureWait(ctx, func() bool {
			err = recoverGuard(ctx, fixture.journal(), nil)
			return err == nil
		})
		return err
	}

	t.Run("the runner's whole group", func(t *testing.T) {
		fixture, record, client, adapter, child := start(t)
		kill(t, -client)
		fixture.requireRecovery(t, adapter, child, record.GuardPID)
		if !fixture.readRecord(t).GroupGone {
			t.Fatal("the supervisor must write the proof after its runner died")
		}
	})

	t.Run("every process at once", func(t *testing.T) {
		fixture, record, client, adapter, child := start(t)
		kill(t, record.SupervisorPID)
		kill(t, -record.GroupID)
		kill(t, -client)
		if err := recovered(t, fixture); err != nil {
			t.Fatalf("the next runner must prove the empty group gone by counting, got %v", err)
		}
		fixture.requireGone(t, adapter, child, record.GuardPID)
		if !fixture.readRecord(t).GroupGone {
			t.Fatal("the next runner must save the proof that it counted")
		}
	})

	t.Run("only the supervisor and the runner", func(t *testing.T) {
		fixture, record, client, adapter, _ := start(t)
		defer kill(t, -record.GroupID)
		kill(t, record.SupervisorPID)
		kill(t, -client)
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()
		guardFixtureWait(ctx, func() bool { return !fixture.live(record.SupervisorPID) })
		err := recoverGuard(ctx, fixture.journal(), nil)
		var running *EarlierAgentRunning
		if !errors.As(err, &running) || running.AgentID != record.AgentID || running.StartID != record.StartID ||
			running.Group != record.GroupID || !errors.Is(err, errGuardUnproved) {
			t.Fatalf("the next runner must name the agent, the start and the group that still run, got %v", err)
		}
		if !fixture.live(adapter) || fixture.readRecord(t).GroupGone {
			t.Fatal("the next runner must leave the running group alone and write no proof")
		}
	})
}

// TestSprint9GuardGroupEmpty checks the count of item C9-2: only two censuses in a row that find
// no member at all prove a group gone. A zombie is a member.
func TestSprint9GuardGroupEmpty(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		answers [][]guardMember
		gone    bool
	}{
		{name: "two empty censuses", answers: [][]guardMember{nil, nil}, gone: true},
		{name: "a zombie", answers: [][]guardMember{{{pid: 40, start: 1, exited: true}}, nil}},
		{name: "a member in the second census", answers: [][]guardMember{nil, {{pid: 41, start: 2}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			census := func(group int) ([]guardMember, error) {
				if group != 4000 {
					t.Fatalf("the census asked for group %d", group)
				}
				answer := test.answers[calls]
				calls++
				return answer, nil
			}
			if gone, err := guardGroupEmpty(census, 4000); err != nil || gone != test.gone {
				t.Fatalf("the count decided %t, want %t", gone, test.gone)
			}
		})
	}
	failed := errors.New("the census failed")
	if gone, err := guardGroupEmpty(func(int) ([]guardMember, error) { return nil, failed }, 4000); gone || err == nil {
		t.Fatal("a failed census must not prove a group gone")
	}
}

// TestSprint9RecoverNamesEarlierAgent checks that Runner.Recover returns the named error, so the
// runner's output can name the agent, its start and its group.
func TestSprint9RecoverNamesEarlierAgent(t *testing.T) {
	// Serial. This case changes the shared guardCensus setting.
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Skip("the boot identity cannot be read")
	}
	root := claimTestRoot(t)
	r, err := New(t.Context(), Options{StateDir: root, Limit: 1, RunID: "run-2",
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 0, nil }})
	if err != nil {
		t.Fatal("open the runner")
	}
	// The recorded processes do not exist. A census of their group finds a member, as a group
	// whose leader died while its adapter lives on.
	record := guardJournal{AgentID: "worker-1", StartID: "start-1", RunID: "run-1", Phase: guardGuarded,
		SupervisorPID: 2_000_001, SupervisorStartTime: 1, GuardPID: 2_000_002, GroupID: 2_000_002,
		GuardStartTime: 1, BootIdentity: boot}
	if r.saveJournal(record) != nil {
		t.Fatal("save the earlier runner's record")
	}
	previous := guardCensus
	guardCensus = func(group int) ([]guardMember, error) {
		return []guardMember{{pid: 2_000_003, start: 5}}, nil
	}
	defer func() { guardCensus = previous }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = r.Recover(ctx)
	var running *EarlierAgentRunning
	if !errors.As(err, &running) || running.AgentID != "worker-1" || running.StartID != "start-1" || running.Group != 2_000_002 {
		t.Fatalf("Recover must name the earlier agent that still runs, got %v", err)
	}
	if saved, err := readGuardJournal(r.journalPath("start-1")); err != nil || saved.GroupGone {
		t.Fatal("a group with a member must not be proved gone")
	}

	guardCensus = func(int) ([]guardMember, error) { return nil, nil }
	if err := recoverGuard(ctx, r.journalPath("start-1"), nil); err != nil {
		t.Fatalf("an empty group must be proved gone by counting, got %v", err)
	}
	if saved, err := readGuardJournal(r.journalPath("start-1")); err != nil || !saved.GroupGone {
		t.Fatal("the proof of the count must be saved")
	}
}
