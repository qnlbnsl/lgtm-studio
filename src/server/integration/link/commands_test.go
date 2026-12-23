package linktest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// This group took 42 seconds alone with the race detector on 2026-11-29, four cases at a time (pairedParallel).
// Its longest case, the replay at twenty-two hours and thirty minutes, took 17 seconds. The cases age their commands
// in the database and wait for no limit of the product.
func TestLinkCommandAttemptsAcrossReconnect(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	t.Run("active scan", func(t *testing.T) {
		t.Parallel()
		f := newCommandFixture(t, relayControls{})
		run, firstLeg := f.startApproved(t, 0)
		firstGeneration := generation(t, f)
		f.probe.arm(t)
		requestScan(t, f)
		first := waitForCommand(t, firstLeg, scanAction, 0)
		pid := f.probe.heldPID(t)
		f.probe.setVersion(t, "2.0.0")

		firstLeg.cut()
		receive(t, firstLeg.done, "the first command stream to close")
		retryLeg := receive(t, f.relay.legs, "a new stream on the same runner state")
		retry := waitForCommand(t, retryLeg, scanAction, 0)
		requireRetry(t, first, retry)
		waitForClientToProcessReplies(t, retryLeg)
		waitForCommittedInventory(t, f, "2.0.0")
		if unix.Kill(pid, 0) != nil {
			t.Fatal("The requested scan probe stopped before the pending attempt could be checked.")
		}
		if slices.ContainsFunc(retryLeg.observe().results, func(result noticeResult) bool { return result.id == retry.id }) {
			t.Fatal("The delivered scan attempt sent a result while the probe was held.")
		}
		requirePending(t, f.db, retry)
		f.probe.release(t, "3.0.0")
		if generation(t, f) <= firstGeneration {
			t.Fatal("The retried scan did not arrive on a newer stream generation.")
		}
		waitForResult(t, retryLeg, retry, commandFailed)
		waitForStoredResult(t, f.db, retry, "failed")
		receive(t, firstLeg.requestsDone, "the first command stream's last runner frame")
		if slices.ContainsFunc(firstLeg.observe().results, func(result noticeResult) bool { return result.id == first.id }) {
			t.Fatal("The cut stream received a result for the held scan.")
		}
		f.probe.requireRuns(t, 3)

		f.probe.setVersion(t, "4.0.0")
		requestScan(t, f)
		later := waitForCommand(t, retryLeg, scanAction, 1)
		if later.id == first.id || later.attempt != 1 {
			t.Fatal("A later scan did not begin as a new command.")
		}
		waitForResult(t, retryLeg, later, commandDone)
		waitForStoredResult(t, f.db, later, "done")
		waitForInventory(t, f, "4.0.0")
		f.probe.requireRuns(t, 4)
		run.stop(t)
		receive(t, retryLeg.requestsDone, "the retry stream's last runner frame")
		var results []noticeResult
		for _, result := range retryLeg.observe().results {
			if result.id == retry.id {
				results = append(results, result)
			}
		}
		if len(results) != 1 || results[0].attempt != retry.attempt || results[0].outcome != commandFailed {
			t.Fatal("The scan did not send exactly one result on its latest attempt after probe release.")
		}
	})
	for _, tc := range []struct {
		name string
		age  time.Duration
	}{
		{name: "completed scan"},
		{name: "replay at twenty-two hours and thirty minutes", age: 22*time.Hour + 30*time.Minute},
		{name: "no retry at the twenty-three hour cutoff", age: 23 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testCompletedScanReplay(t, tc.age)
		})
	}
	t.Run("revision one receipt", parallel(testLegacyScanReplay))
}

func testCompletedScanReplay(t *testing.T, age time.Duration) {
	t.Helper()
	var delayWelcome atomic.Bool
	f := newCommandFixture(t, relayControls{
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			if reply.GetWelcome() == nil || !delayWelcome.Swap(false) {
				return true
			}
			delay := time.NewTimer(8 * time.Second)
			defer delay.Stop()
			select {
			case <-delay.C:
				return true
			case <-ctx.Done():
				return false
			}
		},
	})
	run, firstLeg := f.startApproved(t, 0)
	f.probe.setVersion(t, "2.0.0")
	f.dropNext.Store(true)
	requestScan(t, f)
	first := waitForCommand(t, firstLeg, scanAction, 0)
	waitForResult(t, firstLeg, first, commandDone)
	waitForInventory(t, f, "2.0.0")
	run.stop(t)
	receive(t, firstLeg.done, "the completed scan's original stream to close")
	requirePending(t, f.db, first)
	requireReceipt(t, f.opts, first, commandDone)
	f.probe.requireRuns(t, 2)

	if age != 0 {
		f.server.Stop(t)
		first.expiry = scalar[time.Time](t, f.db, `
UPDATE link_commands SET expires_at=clock_timestamp()-($2 * interval '1 second')
WHERE id=$1 RETURNING expires_at`, first.id, age.Seconds())
		withClosedRunnerDB(t, f.opts, true, func(db *bolt.DB) error {
			return db.Update(func(tx *bolt.Tx) error {
				bucket := tx.Bucket([]byte("receipts"))
				key := []byte(first.id)
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(bucket.Get(key), &fields); err != nil {
					return err
				}
				expiry, err := json.Marshal(first.expiry)
				if err != nil {
					return err
				}
				fields["expires_at"] = expiry
				data, err := json.Marshal(fields)
				if err != nil {
					return err
				}
				return bucket.Put(key, data)
			})
		})
		requireReceipt(t, f.opts, first, commandDone)
		f.server.Restart(t)
		f.page = f.server.Clients(t)
		delayWelcome.Store(age < 23*time.Hour)
	}
	f.probe.setVersion(t, "3.0.0")
	run = startRunner(t, f.opts)
	retryLeg := receive(t, f.relay.legs, "the relaunched runner's stream")
	waitForInventory(t, f, "3.0.0")
	if age >= 23*time.Hour {
		// Delivery of a later scan proves the live worker selected past the old row.
		requestScan(t, f)
		next := waitForCommand(t, retryLeg, scanAction, 0)
		if next.id == first.id || next.attempt != 1 {
			t.Fatal("The server retried a command at or past the twenty-three hour cutoff.")
		}
		waitForResult(t, retryLeg, next, commandDone)
		waitForStoredResult(t, f.db, next, "done")
		requirePending(t, f.db, first)
		f.probe.requireRuns(t, 4)
		return
	}
	retry := waitForCommand(t, retryLeg, scanAction, 0)
	requireRetry(t, first, retry)
	waitForResult(t, retryLeg, retry, commandDone)
	waitForStoredResult(t, f.db, retry, "done")
	run.stop(t)
	requireReceipt(t, f.opts, retry, commandDone)
	f.probe.requireRuns(t, 3)
}

func testLegacyScanReplay(t *testing.T) {
	t.Helper()
	// The archived revision 1 runner finished this scan at attempt 1.
	const id = "00000065-0000-7000-8000-000000000065"
	const originalReceipt = `{"version":1,"expires_at":"2099-01-01T01:00:00Z","state":"finished","result":"AQ=="}`
	result := make(chan *linkv1.CommandResult, 1)
	f := newCommandFixture(t, relayControls{observeResult: func(reply *linkv1.CommandResult) {
		if reply.GetCommandId() == id {
			select {
			case result <- proto.CloneOf(reply):
			default:
			}
		}
	}})
	legacy, err := os.ReadFile(filepath.Join("..", "..", "..", "runner", "internal", "link", "testdata", "client-v1.db"))
	if err != nil || os.WriteFile(filepath.Join(f.opts.StateDir, "runner.db"), legacy, 0o600) != nil {
		t.Fatal("Could not copy the genuine revision 1 runner database.")
	}
	expiry := time.Date(2099, 1, 1, 1, 0, 0, 0, time.UTC)
	seedDispatchedScan(t, f, id, expiry)
	installAudit(t, f.db, f.id, 0)

	run, leg := f.startApproved(t, 0)
	retry := waitForCommand(t, leg, scanAction, 0)
	if retry.id != id || retry.attempt != 2 {
		t.Fatal("The server did not retry the legacy scan as attempt 2.")
	}
	reply := receive(t, result, "the legacy scan result on the wire")
	if reply.GetAttempt() != retry.attempt || reply.GetOutcome() != commandDone || reply.GetLastEventNumber() != 0 {
		t.Fatal("The legacy receipt did not replay its done outcome with a zero watermark.")
	}
	waitForStoredResult(t, f.db, retry, "done")
	// The new process reports Facts 4, HarnessesFound 5 and an empty
	// AgentStarts 6. Its Claude Code inventory brings DescribeHarness, whose
	// report is 7. Neither of the last two changes an audited machine column.
	if got := waitForFreshAgentStarts(t, leg, 3); got != 6 {
		t.Fatalf("The new process sent its AgentStarts as %d, want 6.", got)
	}
	waitForAck(t, leg, 6)
	if got := waitForDescribeAnswer(t, f, leg); got != 7 {
		t.Fatalf("The description report was %d, want 7.", got)
	}
	waitForClientToProcessReplies(t, leg)
	run.stop(t)
	if trace := leg.observe(); trace.hello.first != 4 ||
		!slices.Equal(trace.events, []uint64{1, 2, 3, 4, 5, 6, 7}) ||
		!slices.Equal(trace.acks, []uint64{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatal("The legacy outbox did not replay each retained event before the new process reports.")
	}
	if got := mark(t, f.db, f.id); got != 7 {
		t.Fatalf("The legacy replay advanced through %d, want 7.", got)
	}
	checkAuditWithout(t, f.db, 0, 7, 6, 7)
	requireAcknowledgedOutbox(t, f.opts, 7)
	f.probe.requireRuns(t, 1)
	withClosedRunnerDB(t, f.opts, false, func(db *bolt.DB) error {
		return db.View(func(tx *bolt.Tx) error {
			if !bytes.Equal(tx.Bucket([]byte("receipts")).Get([]byte(id)), []byte(originalReceipt)) {
				return errors.New("the revision 1 receipt bytes changed")
			}
			return nil
		})
	})
}

func seedDispatchedScan(t *testing.T, f *commandFixture, id string, expiry time.Time) {
	t.Helper()
	command := &linkv1.Command{Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}}}
	payload, err := proto.Marshal(command)
	if err != nil {
		t.Fatal("Could not encode the queued scan action.")
	}
	// Restore the previously delivered attempt so the real server sends attempt 2.
	execute(t, f.db, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, sent_stream_id, dispatched)
VALUES ($1, $2, 'scan_harnesses', $3, clock_timestamp(), $4, $1, true)`, id, f.id, payload, expiry)

}

// TestSprintFiveCurrentReceiptReplay loses, in turn, the result of a requested
// scan and the acknowledgement of the scan's retained report on a current
// stream. The reconnected stream must replay the saved receipt with its
// identifier and watermark on a renewed attempt where the server still waits
// for a result. The scan's inventory takes effect once, from one probe run.
func TestSprintFiveCurrentReceiptReplay(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	t.Run("LostResult", func(t *testing.T) {
		t.Parallel()
		testCurrentReceiptReplay(t, false)
	})
	t.Run("LostAcknowledgement", func(t *testing.T) {
		t.Parallel()
		testCurrentReceiptReplay(t, true)
	})
}

func testCurrentReceiptReplay(t *testing.T, loseAck bool) {
	var ackTarget atomic.Uint64
	var dropScan atomic.Pointer[string]
	serverLogs := new(diagnostics)
	f := newCommandFixtureWithOptions(t, servertest.Options{Log: serverLogs}, relayControls{
		dropResult: func(result noticeResult) bool {
			target := dropScan.Load()
			return target != nil && result.id == *target && dropScan.CompareAndSwap(target, nil)
		},
		// Losing the acknowledgement cuts the stream instead of forwarding it.
		beforeReply: func(_ context.Context, reply *linkv1.OpenResponse) bool {
			target := ackTarget.Load()
			return target == 0 || reply.GetEventAck() == nil || reply.GetEventAck().GetThrough() < target ||
				!ackTarget.CompareAndSwap(target, 0)
		},
	})
	run, leg := f.startApproved(t, 0)
	baseline := drainPairedInventory(t, f, leg, "1.0.0")
	installAudit(t, f.db, f.id, 0)
	report := baseline + 1
	// Hold the scan's probe until the loss is aimed at this scan alone.
	f.probe.arm(t)
	requestScan(t, f)
	first := waitForCommand(t, leg, scanAction, 0)
	f.probe.heldPID(t)
	if loseAck {
		ackTarget.Store(report)
	} else {
		dropScan.Store(&first.id)
	}
	f.probe.setVersion(t, "2.0.0")
	f.probe.release(t, "2.0.0")
	if loseAck {
		receive(t, leg.done, "the stream that lost the scan report's acknowledgement to close")
	} else {
		if got := waitForResult(t, leg, first, commandDone); got.lastEventNumber != report {
			t.Fatalf("The scan result named watermark %d, want its report %d.", got.lastEventNumber, report)
		}
		waitForAck(t, leg, report)
		waitForInventory(t, f, "2.0.0")
		requirePending(t, f.db, first)
		leg.cut()
		receive(t, leg.done, "the stream that lost the scan result to close")
	}
	receive(t, leg.requestsDone, "the first stream's request forwarding to stop")
	runs := len(f.probe.entries(t))

	// A result forwarded just before the cut may still be lost with the stream.
	// The server either stored it or offers the scan again on the next stream.
	next := receive(t, f.relay.legs, "the reconnected stream on the same runner state")
	var delivered bool
	waitFor(t, 12*time.Second, "the stored scan result or its next attempt", func() bool {
		delivered = scalar[bool](t, f.db, `
SELECT EXISTS (SELECT FROM link_commands WHERE id=$1 AND attempt=$2 AND outcome='done' AND finished_at IS NOT NULL)`,
			first.id, first.attempt)
		return delivered || slices.ContainsFunc(next.observe().commands, func(command commandDelivery) bool {
			return command.kind == scanAction
		})
	})
	if !loseAck && delivered {
		t.Fatal("The server stored the scan result that the relay dropped.")
	}
	if !delivered {
		retry := waitForCommand(t, next, scanAction, 0)
		requireRetry(t, first, retry)
		if got := waitForResult(t, next, retry, commandDone); got.lastEventNumber != report {
			t.Fatalf("The replayed receipt named watermark %d, want the original %d.", got.lastEventNumber, report)
		}
		waitForStoredResult(t, f.db, retry, "done")
	}
	current := drainPairedInventory(t, f, next, "2.0.0")
	if delivered && slices.ContainsFunc(next.observe().commands, func(command commandDelivery) bool {
		return command.kind == scanAction
	}) {
		t.Fatal("The server retried a scan whose result it had stored.")
	}
	run.stop(t)
	requireAcknowledgedOutbox(t, f.opts, current)
	// The reconnected stream's own inventory is the only probe run after the cut.
	f.probe.requireRuns(t, runs+1)
	serverLogs.mu.Lock()
	applied := 0
	for _, entry := range serverLogs.entries {
		if entry.Message == "link_event_applied" && entry.Sequence == report {
			applied++
		}
	}
	serverLogs.mu.Unlock()
	priors := scalar[[]uint64](t, f.db, "SELECT coalesce(array_agg(prior ORDER BY ordinal), '{}') FROM linktest_audit")
	// Exactly one audit row has the scan report's prior mark, and the first row
	// after the baseline is that one.
	if applied != 1 || countPrior(priors, baseline) != 1 || len(priors) == 0 || priors[0] != baseline {
		t.Fatalf("The scan report was applied %d times with audit priors %v, want one inventory change at prior %d.", applied, priors, baseline)
	}
}

func countPrior(priors []uint64, prior uint64) int {
	n := 0
	for _, got := range priors {
		if got == prior {
			n++
		}
	}
	return n
}

func TestLinkRestartReplaysAfterDroppedResult(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	var firstRestart atomic.Pointer[linkv1.Command]
	var dropped atomic.Bool
	f := newCommandFixture(t, relayControls{
		beforeReply: func(_ context.Context, reply *linkv1.OpenResponse) bool {
			if command := reply.GetCommand(); command.GetRestart() != nil && command.GetAttempt() == 1 {
				firstRestart.Store(command)
			}
			return true
		},
		dropResult: func(result noticeResult) bool {
			command := firstRestart.Load()
			if command == nil || result.id != command.GetId() || result.attempt != command.GetAttempt() {
				return false
			}
			dropped.Store(true)
			return true
		},
	})
	firstRun, firstLeg := f.startApproved(t, 75)
	requestRestart(t, f)
	first := waitForCommand(t, firstLeg, restartAction, 0)
	waitForResult(t, firstLeg, first, commandDone)
	firstRun.expectExit(t, 75)
	receive(t, firstLeg.done, "the restarted runner's first stream to close")
	if !dropped.Load() {
		t.Fatal("The relay did not drop the first restart result.")
	}
	requirePending(t, f.db, first)
	requireReceipt(t, f.opts, first, commandDone)

	relaunched := startRunner(t, f.opts)
	retryLeg := receive(t, f.relay.legs, "the stream from the relaunched runner")
	retry := waitForCommand(t, retryLeg, restartAction, 0)
	requireRetry(t, first, retry)
	waitForResult(t, retryLeg, retry, commandDone)
	waitForStoredResult(t, f.db, retry, "done")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	// A subsequent command must still run on the replay stream.
	requestScan(t, f)
	scan := waitForCommand(t, retryLeg, scanAction, 0)
	waitForResult(t, retryLeg, scan, commandDone)
	waitForStoredResult(t, f.db, scan, "done")
	relaunched.stop(t)
	requireReceipt(t, f.opts, retry, commandDone)
}

func TestLinkSameStreamApproval(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	for _, tc := range []struct {
		name string
		age  time.Duration
	}{
		{name: "unaged notice"},
		{name: "expired notice", age: 5 * time.Second},
		{name: "notice expired more than a day ago", age: 25 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const machineName = "Approval fixture"
			reports := make(chan struct{})
			release := sync.OnceFunc(func() { close(reports) })
			defer release()
			f := newCommandFixture(t, relayControls{releaseReports: func() <-chan struct{} { return reports }})
			if tc.age != 0 {
				ageInsertedCommand(t, f, stateAction, tc.age)
			}
			run := startRunner(t, f.opts)
			leg := receive(t, f.relay.legs, "the waiting machine's stream")
			welcome := waitForWelcome(t, leg)
			if welcome.approval != linkv1.Approval_APPROVAL_WAITING {
				t.Fatal("The waiting runner did not receive waiting standing in Welcome.")
			}
			originalGeneration := generation(t, f)
			if connect.CodeOf(f.scan(t.Context())) != connect.CodeFailedPrecondition ||
				connect.CodeOf(f.restart(t.Context())) != connect.CodeFailedPrecondition {
				t.Fatal("The signed-in action routes did not both refuse the waiting machine.")
			}
			if len(leg.observe().commands) != 0 ||
				scalar[int](t, f.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1", f.id) != 0 {
				t.Fatal("A refused waiting-machine action queued or delivered a command.")
			}
			approvedAt := time.Now()
			approve(t, f.page, f.id, machineName)
			notice := waitForCommand(t, leg, stateAction, 0)
			if notice.attempt != 1 || notice.revision <= welcome.revision {
				t.Fatal("The original stream did not receive the first delivery of the new standing revision.")
			}
			if tc.age != 0 && (notice.expiry.After(approvedAt.Add(-tc.age+time.Second)) ||
				notice.expiry.Before(approvedAt.Add(-tc.age-time.Second))) {
				t.Fatal("The first state delivery did not carry the expiry placed by the fixture.")
			}
			row := waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_JOINING)
			if row.GetHarnessesScanned() || mark(t, f.db, f.id) != welcome.mark {
				t.Fatal("The joining observation did not precede the approved reports.")
			}
			release()
			waitForResult(t, leg, notice, commandDone)
			waitForStoredResult(t, f.db, notice, "done")
			waitForInventory(t, f, "1.0.0")
			if time.Since(approvedAt) > 30*time.Second || generation(t, f) != originalGeneration {
				t.Fatal("Approval did not reach online on the original generation within thirty seconds.")
			}
			inventory := waitForFreshAgentStarts(t, leg, welcome.mark)
			waitForAck(t, leg, inventory)
			baseline := leg.observe()
			if !slices.ContainsFunc(baseline.reports, func(report reportDelivery) bool { return report.facts }) ||
				!slices.ContainsFunc(baseline.reports, func(report reportDelivery) bool { return report.harnesses }) {
				t.Fatal("The original stream did not send both approved reports.")
			}

			repeated := injectCommand(t, leg, &linkv1.Command{
				Id: notice.id, Attempt: notice.attempt + 1, ExpiresAt: timestamppb.New(notice.expiry),
				Action: &linkv1.Command_SetState{SetState: &linkv1.SetState{State: &linkv1.MachineState{
					Approval: linkv1.Approval_APPROVAL_APPROVED, Revision: notice.revision, Name: machineName,
				}}},
			})
			waitForResult(t, leg, repeated, commandDone)
			// The requested report is a positive control after the duplicate notice.
			f.probe.setVersion(t, "2.0.0")
			requestScan(t, f)
			scan := waitForCommand(t, leg, scanAction, 0)
			waitForResult(t, leg, scan, commandDone)
			waitForStoredResult(t, f.db, scan, "done")
			waitForInventory(t, f, "2.0.0")
			run.stop(t)
			receive(t, leg.done, "the approval stream to close after the runner stops")
			f.probe.requireRuns(t, 2)
			assertOneInventory(t, baseline, leg.observe())
			if slices.ContainsFunc(leg.observeSprintFive().reports, func(report sprintFiveRelayReport) bool {
				return report.kind == "agent_starts" && report.number > inventory
			}) {
				t.Fatal("The repeated revision sent another fresh AgentStarts report.")
			}
		})
	}
}

func assertOneInventory(t *testing.T, before, after legObservation) {
	t.Helper()
	var facts, inventories int
	for _, event := range after.reports[len(before.reports):] {
		if event.facts {
			facts++
		}
		if event.harnesses {
			inventories++
		}
	}
	if facts != 0 || inventories != 1 {
		t.Fatalf("After the repeated revision, the original stream sent %d extra facts and %d inventory reports, want zero facts and one requested inventory.", facts, inventories)
	}
}

func ageInsertedCommand(t *testing.T, f *commandFixture, action string, age time.Duration) {
	t.Helper()
	execute(t, f.db, `
CREATE TABLE linktest_command_age (machine_id text, action text, age_seconds bigint);
CREATE FUNCTION linktest_age_command() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE age bigint;
BEGIN
    SELECT age_seconds INTO age FROM linktest_command_age
    WHERE machine_id = NEW.machine_id AND action = NEW.action;
    IF FOUND THEN
        NEW.expires_at := clock_timestamp() - age * interval '1 second';
        DELETE FROM linktest_command_age WHERE machine_id = NEW.machine_id AND action = NEW.action;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER linktest_age_command BEFORE INSERT ON link_commands
FOR EACH ROW EXECUTE FUNCTION linktest_age_command();
`)
	execute(t, f.db, "INSERT INTO linktest_command_age VALUES ($1,$2,$3)", f.id, action, int64(age.Seconds()))
}

func TestLinkScanDoesNotDelayRestart(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	t.Run("restart bypasses the queued scan", func(t *testing.T) {
		t.Parallel()
		restartAtRelay := make(chan struct{})
		passRestart := make(chan struct{})
		release := sync.OnceFunc(func() { close(passRestart) })
		arrived := sync.OnceFunc(func() { close(restartAtRelay) })
		defer release()
		f := newCommandFixture(t, relayControls{
			beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
				if reply.GetCommand().GetRestart() == nil {
					return true
				}
				arrived()
				select {
				case <-passRestart:
					return true
				case <-ctx.Done():
					return false
				}
			},
		})
		run, leg := f.startApproved(t, 75)
		f.probe.arm(t)
		started := time.Now()
		requestScan(t, f)
		first := waitForCommand(t, leg, scanAction, 0)
		pid := f.probe.heldPID(t)
		requestScan(t, f)
		requestRestart(t, f)
		receive(t, restartAtRelay, "the restart to reach the relay ahead of the queued scan")
		requireUnclaimedScan(t, f, first)
		release()
		restart := waitForCommand(t, leg, restartAction, 0)
		waitForResult(t, leg, first, commandFailed)
		waitForResult(t, leg, restart, commandDone)
		// The held child has no release input. It must be reaped before its normal timeout.
		if !errors.Is(unix.Kill(pid, 0), unix.ESRCH) || time.Since(started) >= 3*time.Second {
			t.Fatal("The restart did not cancel the held probe within its normal scan budget.")
		}
		run.expectExit(t, 75)
		waitForStoredResult(t, f.db, restart, "done")
		requireReceipt(t, f.opts, first, commandFailed)
		requireReceipt(t, f.opts, restart, commandDone)
		f.probe.requireRuns(t, 2)
	})

	t.Run("the queued scan follows completion on the same stream", func(t *testing.T) {
		t.Parallel()
		f := newCommandFixture(t, relayControls{})
		_, leg := f.startApproved(t, 0)
		f.probe.arm(t)
		requestScan(t, f)
		first := waitForCommand(t, leg, scanAction, 0)
		f.probe.heldPID(t)
		f.probe.setVersion(t, "3.0.0")
		requestScan(t, f)
		requireUnclaimedScan(t, f, first)
		f.probe.release(t, "2.0.0")
		waitForResult(t, leg, first, commandDone)
		waitForStoredResult(t, f.db, first, "done")
		second := waitForCommand(t, leg, scanAction, 1)
		if second.id == first.id || second.attempt != 1 {
			t.Fatal("The next delivery was not the queued scan's first attempt.")
		}
		waitForResult(t, leg, second, commandDone)
		waitForStoredResult(t, f.db, second, "done")
		waitForInventory(t, f, "3.0.0")
		f.probe.requireRuns(t, 3)
	})
}

func requireUnclaimedScan(t *testing.T, f *commandFixture, first commandDelivery) {
	t.Helper()
	if !scalar[bool](t, f.db, `
SELECT count(*) = 1 AND bool_and(sent_stream_id IS NULL AND NOT dispatched AND outcome IS NULL AND attempt=1)
FROM link_commands WHERE machine_id=$1 AND action='scan_harnesses' AND id<>$2`, f.id, first.id) {
		t.Fatal("The second scan was not queued and unclaimed while the first scan was held.")
	}
}

func TestLinkBusyScanExpiry(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	f := newCommandFixture(t, relayControls{})
	run, leg := f.startApproved(t, 0)
	ageInsertedCommand(t, f, scanAction, 5*time.Second)
	requestScan(t, f)
	expired := waitForCommand(t, leg, scanAction, 0)
	if !expired.expiry.Before(time.Now()) {
		t.Fatal("The first scan was not expired when the runner received it.")
	}
	waitForResult(t, leg, expired, commandExpired)
	waitForStoredResult(t, f.db, expired, "expired")
	f.probe.requireRuns(t, 1)

	readTx := observeRunnerTransactions(t, f.opts)
	waitFor(t, time.Second, "the initial reports to leave the runner outbox", func() bool {
		_, queued := readTx()
		return queued == 0
	})
	f.probe.arm(t)
	requestScan(t, f)
	active := waitForCommand(t, leg, scanAction, 1)
	f.probe.heldPID(t)
	before, _ := readTx()
	replayed := injectCommand(t, leg, expiredScan(expired.id, expired.attempt+1, expired.expiry))
	waitForResult(t, leg, replayed, commandExpired)
	if after, _ := readTx(); after != before {
		t.Fatalf("The saved expiry advanced the runner database transaction from %d to %d.", before, after)
	}

	// The real server defers the next scan while the active scan remains pending.
	// Deliver a distinct expired scan at the transport boundary to exercise the runner.
	newExpiry := time.Now().Add(-5 * time.Second).UTC()
	fresh := injectCommand(t, leg, expiredScan("0195977c-0000-7000-8000-000000000019", 1, newExpiry))
	fresh.expiry = newExpiry
	waitForResult(t, leg, fresh, commandExpired)
	if after, _ := readTx(); after != before+1 {
		t.Fatalf("The new expiry advanced the runner database transaction from %d to %d, want one commit.", before, after)
	}
	f.probe.requireRuns(t, 2)
	f.probe.release(t, "2.0.0")
	waitForResult(t, leg, active, commandDone)
	waitForStoredResult(t, f.db, active, "done")
	waitForInventory(t, f, "2.0.0")
	run.stop(t)
	requireReceipt(t, f.opts, expired, commandExpired)
	requireReceipt(t, f.opts, fresh, commandExpired)
}

func expiredScan(id string, attempt uint32, expiry time.Time) *linkv1.Command {
	return &linkv1.Command{
		Id: id, Attempt: attempt, ExpiresAt: timestamppb.New(expiry),
		Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}},
	}
}
