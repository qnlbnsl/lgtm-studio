package link

import (
	"bytes"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A command of an agent that an earlier process began is handed to the start's keeper again when
// this process attached that keeper. It is answered interrupted when the keeper is gone, or when
// the earlier process never wrote its start, and a later process can hand it over once more.
func TestKeptCommandIsHandedToItsKeeperAgain(t *testing.T) {
	t.Parallel()
	f, _ := newState(t)
	s := mustCreate(t, f, StoreOptions{})
	kept, gone := uid(101), uid(102)
	handed, lost, unmarked, twice := cmdAt(1, time.Hour), cmdAt(2, time.Hour), cmdAt(3, time.Hour), cmdAt(4, time.Hour)
	for _, c := range []Command{handed, lost, unmarked, twice} {
		if d, _, err := s.Begin(c, tNow); err != nil || d != DecisionRun {
			t.Fatalf("Begin gave %v, %v", d, err)
		}
	}
	for c, start := range map[Command]string{handed: kept, lost: gone, twice: kept} {
		if err := s.markAgentCommand(c.ID, start); err != nil {
			t.Fatalf("the start of a running command was not written: %v", err)
		}
	}

	// The next process seals the earlier process's commands at its boundary, and then knows its
	// attached keepers.
	next := func(s *Store) *Store {
		t.Helper()
		s = reopen(t, f, s, StoreOptions{})
		if err := s.prepareRun(); err != nil {
			t.Fatal(err)
		}
		s.setKeptStarts(func(start string) bool { return start == kept })
		return s
	}
	s = next(s)
	if d, _, err := s.Begin(handed, tNow); err != nil || d != DecisionRun {
		t.Fatalf("a command of a kept start gave %v, %v, want it run again", d, err)
	}
	if d, _, err := s.Begin(handed, tNow); err != nil || d != DecisionRunning {
		t.Fatalf("a repeated attempt of the handed command gave %v, %v", d, err)
	}
	done := []byte{byte(outcomeDone)}
	if err := s.Finish(handed.ID, done); err != nil {
		t.Fatal(err)
	}
	if d, r, err := s.Begin(handed, tNow); err != nil || d != DecisionReplay || !bytes.Equal(r, done) {
		t.Fatalf("the handed command replayed %v, %q, %v", d, r, err)
	}
	for name, c := range map[string]Command{"a gone keeper": lost, "no written start": unmarked} {
		if d, _, err := s.Begin(c, tNow); err != nil || d != DecisionInterrupted {
			t.Fatalf("the command with %s gave %v, %v, want interrupted", name, d, err)
		}
	}

	// A command that this process handed over and did not finish goes to the keeper once more.
	if d, _, err := s.Begin(twice, tNow); err != nil || d != DecisionRun {
		t.Fatalf("the second command gave %v, %v", d, err)
	}
	s = next(s)
	if d, _, err := s.Begin(twice, tNow); err != nil || d != DecisionRun {
		t.Fatalf("a command handed over by the previous process gave %v, %v", d, err)
	}
	if d, _, err := s.Begin(lost, tNow); err != nil || d != DecisionInterrupted {
		t.Fatalf("an answered interruption gave %v, %v", d, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// A report of a kept start waits until this process numbered its first AgentStarts, and the
// waiting report is woken then. A report of another start is numbered at once.
func TestKeptReportsWaitForTheFirstInventory(t *testing.T) {
	t.Parallel()
	f, _ := newState(t)
	s := mustCreate(t, f, StoreOptions{})
	t.Cleanup(func() { _ = s.Close() })
	run := sprint5ID(12)
	r := &clientRun{
		ctx: t.Context(), store: s, opts: RunOptions{Filter: NewOutgoingFilter()},
		prepared: true, runnerFault: make(chan error, 1),
	}
	kept := sprint5ID(21)
	r.keptStart = func(start string) (bool, bool) { return start == kept, true }

	held := sprint5TextEvent(run)
	if reportStart(held) != kept {
		t.Fatal("the report's start was not read")
	}
	if number, err := r.emitKept(t.Context(), held); number != 0 || err != nil {
		t.Fatalf("a report of a kept start was numbered %d, %v before the first AgentStarts", number, err)
	}
	other := proto.CloneOf(held)
	other.GetThreadOutput().StartId = sprint5ID(22)
	if number, err := r.emitKept(t.Context(), other); number != 1 || err != nil {
		t.Fatalf("a report of another start was numbered %d, %v", number, err)
	}
	if reportStart(sprint5Inventory(run, 1)) != "" {
		t.Fatal("an inventory names a start")
	}

	space := s.spaceAvailable()
	r.inventoryNumbered()
	select {
	case <-space:
	default:
		t.Fatal("the waiting report was not woken by the first AgentStarts")
	}
	if number, err := r.emitKept(t.Context(), held); number != 2 || err != nil {
		t.Fatalf("a report of a kept start was numbered %d, %v after the first AgentStarts", number, err)
	}
}

// A tool call is held for 10 minutes, so that a restart of the server does not fail it.
func TestToolCallBudgetCoversAnOutage(t *testing.T) {
	t.Parallel()
	if NewCalls().toolBudget != 10*time.Minute {
		t.Fatal("a tool call is not held for 10 minutes")
	}
	// The report reasons of a restart of the machine and of an update pass the client's check.
	for _, reason := range []linkv1.AgentReportReason{
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_UPDATED,
	} {
		if !validEndReason(reason) {
			t.Fatalf("AgentEnded with %s is refused", reason)
		}
	}
	if !validStartFailureReason(linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED) {
		t.Fatal("AgentStartFailed with machine restarted is refused")
	}
}
