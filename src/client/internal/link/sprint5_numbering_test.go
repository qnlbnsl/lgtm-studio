package link

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint5HelloNumberingFence(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, test := range []struct {
		name string
		mark uint64
	}{
		{"one past Hello", 2},
		{"higher than the first candidate", 19},
		{"lost Welcome", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) { testSprint5HelloFence(t, test.mark) })
		})
	}
	t.Run("terminal damage keeps pending evidence", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5TerminalNumbering)
	})
}

func testSprint5HelloFence(t *testing.T, mark uint64) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	last := uint64(1)
	oldInventory := sprint5Inventory(sprint5ID(10), 1)
	if n, err := store.Append(sprint5RawReport(t, oldInventory)); n != last || err != nil {
		t.Fatal("could not number the previous run's inventory")
	}
	inherited := sprint5Commands("/fixture/repo")[0]
	if decision, _, err := store.Begin(receiptCommand(inherited), tNow); err != nil || decision != DecisionRun {
		t.Fatal("could not persist the inherited start")
	}
	store = reopen(t, f.opts.Folder, store, StoreOptions{})
	adoption := make(chan struct{}, 1)
	resume := make(chan struct{})
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		adoption <- struct{}{}
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}
	f.configure(t, store)

	leg, ended := f.openAttempt(t)
	hello := requireHistoryHello(t, f.runPeerFixture, leg, last+1, 0, last)
	runID := hello.GetRunId()
	if hello.GetLastEventNumber() < last {
		t.Fatal("Hello failed to include the previous inventory's already committed number")
	}
	text := sprint5TextEvent(runID)
	release := sprint5ActionReport(runID, sprint5Commands("/fixture/repo")[3])
	for _, event := range []*linkv1.Event{text, release} {
		n, err := f.run.tryAppendEvent(t.Context(), event)
		if n != 0 || err != nil || store.Next() != last+1 || store.Len() != 1 {
			t.Fatal("a runner candidate was numbered between the Hello sample and reconciliation")
		}
	}
	floor := mark
	if mark == 0 {
		leg.refuse <- peerError(connect.CodeUnavailable, "", "")
		if err := receiveNow(t, ended, "the lost Welcome did not end the attempt"); err == nil {
			t.Fatal("the failed attempt reported a usable Welcome")
		}
		floor = last
	} else {
		leg.send(t, welcomeFrame(runWelcome(waitingApproval, 1, mark)))
		receiveNow(t, adoption, "Welcome did not durably reconcile the sampled history")
		if store.Next() != mark+1 || store.Len() != 0 {
			t.Fatal("Welcome did not advance history to the authoritative mark")
		}
	}
	for i, event := range []*linkv1.Event{text, release} {
		want := floor + uint64(i) + 1
		n, err := f.run.tryAppendEvent(t.Context(), event)
		if n != want || err != nil {
			t.Fatalf("the waiting runner report did not take event %d after reconciliation or failed attempt", want)
		}
		rows, err := store.Read(want, 1)
		if err != nil || len(rows) != 1 || rows[0].Seq != want {
			t.Fatal("the waiting runner evidence lost its committed number")
		}
		got, err := decodeNumberedReport(n, rows[0].Payload)
		expected := proto.CloneOf(event)
		expected.Number = n
		if err != nil || !proto.Equal(got, expected) {
			t.Fatal("the retained output or release changed at reconciliation")
		}
		sprint5Receipt(t, store, inherited, receiptInterrupted, last)
	}
	if mark == 0 {
		second, _ := f.openAttempt(t)
		retry := requireHistoryHello(t, f.runPeerFixture, second, last+1, 0, floor+2)
		if retry.GetRunId() != runID {
			t.Fatal("losing Welcome changed the run that sent the queued evidence")
		}
		second.send(t, welcomeFrame(runWelcome(waitingApproval, 1, 0)))
		receiveNow(t, adoption, "the replacement Welcome did not reconcile")
		close(resume)
		event := eventOnLeg(t, second)
		numbered := proto.CloneOf(oldInventory)
		numbered.Number = last
		if !proto.Equal(event, numbered) {
			t.Fatal("the older numbered inventory did not replay unchanged before the current run")
		}
	}
}

func testSprint5TerminalNumbering(t *testing.T) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{})
	if n, err := store.Append([]byte{0xff}); n != 1 || err != nil {
		t.Fatal("could not seed the invalid retained evidence")
	}
	cmd := sprint5Commands("/fixture/repo")[0]
	if decision, _, err := store.Begin(receiptCommand(cmd), tNow); decision != DecisionRun || err != nil {
		t.Fatal("could not persist the inherited receipt before restarting")
	}
	store = reopen(t, f.opts.Folder, store, StoreOptions{})
	f.configure(t, store)
	leg, ended := f.openAttempt(t)
	hello := requireHistoryHello(t, f.runPeerFixture, leg, 2, 0, 1)
	leg.send(t, welcomeFrame(runWelcome(waitingApproval, 1, 8)))
	var fault storeFault
	if err := receiveNow(t, ended, "damage did not terminate the attempt"); !errors.As(err, &fault) ||
		!errors.Is(fault.err, ErrStoreDamaged) {
		t.Fatal("structural damage did not stop the link with its existing diagnosis")
	}
	if n, _ := f.run.tryAppendEvent(t.Context(), sprint5TextEvent(hello.GetRunId())); n != 0 || store.Next() != 2 || store.Len() != 1 {
		t.Fatal("a terminal history fault allowed recovery numbering")
	}
	sprint5Receipt(t, store, cmd, receiptStarted, 0)
}

type sprint5Emitter func(context.Context, *linkv1.Event) (uint64, error)

// runnerForSprint5 uses the production runner for controls that never launch a process.
func runnerForSprint5(t *testing.T, f *sprint5Peer, space func() <-chan struct{}, appendEvent sprint5Emitter) (*runner.Runner, error) {
	t.Helper()
	var r *runner.Runner
	if appendEvent == nil {
		appendEvent = f.run.appendEvent
	}
	emit := func(ctx context.Context, event *linkv1.Event) (uint64, error) {
		return r.CommitRelease(event, func() (uint64, error) { return appendEvent(ctx, event) })
	}
	var err error
	r, err = runner.New(f.run.ctx, runner.Options{
		StateDir: f.opts.Folder.Paths().Dir, RunID: f.run.announcement.id, Limit: 1,
		Emit: emit, SpaceAvailable: space,
		Filter: runner.OutputFilter{SafeKey: func(value string) bool { return !f.opts.Filter.ContainsSecret(value) }},
	})
	if err == nil {
		t.Cleanup(func() { _ = r.Shutdown(context.WithoutCancel(t.Context())) })
	}
	return r, err
}

func TestSprint5SpaceNotification(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, useAdoption := range []bool{false, true} {
		name := "acknowledgement"
		if useAdoption {
			name = "authoritative adoption"
		}
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) { testSprint5SpaceNotification(t, useAdoption) })
		})
	}
}

func testSprint5SpaceNotification(t *testing.T, useAdoption bool) {
	f := newSprint5Peer(t)
	store := mustCreate(t, f.opts.Folder, StoreOptions{MaxEvents: 1})
	if n, err := store.Append(fixtureFactsPayload(t, "one retained report")); n != 1 || err != nil {
		t.Fatal("could not fill the fixture outbox")
	}
	f.configure(t, store)
	// Start with a usable reconciliation and keep one retained row occupying the outbox.
	if _, err := f.run.reconcileHistory(t.Context(), 0); err != nil {
		t.Fatal("could not prepare current history before the capacity probe")
	}
	var attempts atomic.Int32
	firstRefused := make(chan error, 1)
	want := uint64(2)
	if useAdoption {
		want = 8
	}
	appendEvent := func(ctx context.Context, event *linkv1.Event) (uint64, error) {
		number, err := f.run.tryAppendEvent(ctx, event)
		if attempts.Add(1) != 1 {
			return number, err
		}
		if number != 0 || err != nil {
			firstRefused <- errors.New("the full outbox did not decline an append without blocking")
			return number, err
		}
		// Free room after the refusal and before the existing Runner reaches
		// its wait. No subsequent acknowledgement or append can rescue it.
		if useAdoption {
			adopted, err := store.adoptWelcomeMark(ctx, want-1, f.opts.Filter, nil)
			if err != nil || !adopted {
				firstRefused <- errors.New("the capacity fixture could not adopt the higher mark")
				return number, err
			}
		} else if err := store.Ack(1); err != nil {
			firstRefused <- errors.New("the capacity fixture could not acknowledge the retained row")
			return number, err
		}
		firstRefused <- nil
		return number, err
	}

	ctx, cancel := context.WithCancel(f.run.ctx)
	defer cancel()
	r, err := runnerForSprint5(t, f, store.spaceAvailable, appendEvent)
	if err != nil {
		t.Fatal("could not initialize the offline runner")
	}
	stop := sprint5Commands("/fixture/repo")[3].GetStopAgent()
	type result struct {
		outcome linkv1.CommandOutcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := r.Stop(ctx, stop, nil)
		done <- result{outcome, err}
	}()
	if err := receiveNow(t, firstRefused, "the release never attempted to append against a full outbox"); err != nil {
		t.Fatal(err)
	}
	finished := receiveNow(t, done, "the release missed the only space notification after a nonblocking refusal")
	if finished.err != nil || finished.outcome != commandDone || attempts.Load() != 2 {
		t.Fatal("the release did not retry and complete after one space notification")
	}
	rows, err := store.Read(want, 1)
	if err != nil || len(rows) != 1 || rows[0].Seq != want || store.Next() != want+1 {
		t.Fatal("acknowledgement or adoption did not leave one newly numbered release")
	}
	event, err := decodeNumberedReport(want, rows[0].Payload)
	end := event.GetAgentEnded()
	if err != nil || end.GetStartId() != stop.GetStartId() || end.GetAgentId() != stop.GetAgentId() ||
		end.GetRunId() != f.run.announcement.id || end.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
		t.Fatal("the awakened release did not commit the exact stopped identity")
	}
}
