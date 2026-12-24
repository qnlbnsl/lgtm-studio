package linktest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
)

func TestSprintFourReceiptReplay(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	t.Run("R5", func(t *testing.T) {
		t.Parallel()
		t.Run("ServerRestart", func(t *testing.T) {
			t.Parallel()
			t.Run("RetryWhileOpen", func(t *testing.T) { t.Parallel(); testPairedProjectRestart(t, true) })
			t.Run("FirstRetryAfterReport", func(t *testing.T) { t.Parallel(); testPairedProjectRestart(t, false) })
		})
	})
	t.Run("R6", func(t *testing.T) {
		t.Parallel()
		t.Run("InterruptedAfterAppend", parallel(testPairedProjectInterruption))
	})
	t.Run("StandingResult", parallel(testPairedStandingReplay))
	t.Run("ExplicitZero", parallel(testPairedZeroReceipt))
	t.Run("DamagedMetadata", func(t *testing.T) {
		t.Parallel()
		t.Run("MissingWatermark", func(t *testing.T) { t.Parallel(); testPairedDamagedReceipt(t, "") })
		t.Run("InvalidWatermark", func(t *testing.T) { t.Parallel(); testPairedDamagedReceipt(t, `,"last_event_number":-1`) })
	})
	t.Run("R11", func(t *testing.T) {
		t.Parallel()
		t.Run("LegacyReceiptAndBuffer", parallel(testLegacyScanReplay))
	})
}

func testPairedStandingReplay(t *testing.T) {
	t.Helper()
	f := newCommandFixture(t, relayControls{})
	f.dropNext.Store(true)
	approve(t, f.page, f.id, "Standing receipt fixture")
	run := startRunner(t, f.opts)
	leg := receive(t, f.relay.legs, "the original standing stream")
	first := waitForCommand(t, leg, stateAction, 0)
	original := waitForResult(t, leg, first, commandDone)
	if original.lastEventNumber == 0 {
		t.Fatal("The original standing receipt did not have a positive watermark.")
	}
	previousMark := drainPairedInventory(t, f, leg, "1.0.0")
	run.stop(t)
	requireAcknowledgedOutbox(t, f.opts, previousMark)
	requirePending(t, f.db, first)

	// Age only the server deadline. The runner must replay the standing receipt
	// it actually wrote, including its original watermark.
	agedExpiry := scalar[time.Time](t, f.db, `
UPDATE link_commands SET expires_at=clock_timestamp()-interval '25 hours'
WHERE id=$1 RETURNING expires_at`, first.id)
	previous := first
	previousRun := leg.observe().hello.runID
	for _, version := range []string{"2.0.0", "3.0.0"} {
		drop := version == "2.0.0"
		f.dropNext.Store(drop)
		f.probe.setVersion(t, version)
		run := startRunner(t, f.opts)
		leg := receive(t, f.relay.legs, "the next standing replay stream")
		retry := waitForCommand(t, leg, stateAction, 0)
		if retry.id != first.id || retry.attempt != previous.attempt+1 || !retry.expiry.Equal(agedExpiry) ||
			!retry.expiry.Before(time.Now().Add(-24*time.Hour)) {
			t.Fatal("The aged standing command did not retain its identifier and deadline on the next attempt.")
		}
		if got := waitForResult(t, leg, retry, commandDone); got.lastEventNumber != original.lastEventNumber {
			t.Fatalf("The new attempt used watermark %d, want original %d.", got.lastEventNumber, original.lastEventNumber)
		}
		pair := leg.observe().hello
		if pair.runID == "" || pair.runID == previousRun || pair.first != previousMark+1 ||
			waitForWelcome(t, leg).mark != previousMark {
			t.Fatal("The relaunched process did not start with an empty retained prefix and a new run pair.")
		}
		current := drainPairedInventory(t, f, leg, version)
		if current <= original.lastEventNumber || current <= previousMark {
			t.Fatal("The relaunched process did not append independent events beyond the original watermark.")
		}
		if drop {
			requirePending(t, f.db, retry)
		} else {
			waitForStoredResult(t, f.db, retry, "done")
		}
		run.stop(t)
		requireAcknowledgedOutbox(t, f.opts, current)
		previous, previousMark, previousRun = retry, current, pair.runID
	}
	f.probe.requireRuns(t, 3)
}

// drainPairedInventory waits for the fresh reports of an approved stream:
// Facts, HarnessesFound and AgentStarts in that order. The fixture's version
// probe reports Claude Code, so the server then sends DescribeHarness, and the
// drain also waits for the acknowledged HarnessDescribed report that answers it.
// It returns the mark after both.
func drainPairedInventory(t *testing.T, f *commandFixture, leg *relayLeg, version string) uint64 {
	t.Helper()
	waitForInventory(t, f, version)
	welcome := waitForWelcome(t, leg)
	inventory := waitForFreshAgentStarts(t, leg, max(welcome.mark, welcome.lastEventNumber))
	waitForAck(t, leg, inventory)
	described := waitForDescribeAnswer(t, f, leg)
	waitForClientToProcessReplies(t, leg)
	current := mark(t, f.db, f.id)
	if current != max(inventory, described) {
		t.Fatalf("The approved stream committed mark %d, want its AgentStarts %d and description %d.", current, inventory, described)
	}
	return current
}

// waitForDescribeAnswer waits until the server holds no unfinished
// DescribeHarness for the machine. Each applied HarnessesFound that lists
// Claude Code brings one, including a replayed one. It requires a done result
// on the leg for each of them and returns the acknowledged number of the
// highest HarnessDescribed report that the results name.
func waitForDescribeAnswer(t *testing.T, f *commandFixture, leg *relayLeg) uint64 {
	t.Helper()
	waitForCommand(t, leg, describeAction, 0)
	waitFor(t, 20*time.Second, "every DescribeHarness of the machine to finish", func() bool {
		return scalar[bool](t, f.db, `
SELECT NOT EXISTS (SELECT FROM link_commands
WHERE machine_id=$1 AND action='describe_harness' AND finished_at IS NULL)`, f.id)
	})
	var described uint64
	for _, command := range leg.observe().commands {
		if command.kind != describeAction {
			continue
		}
		result := waitForResult(t, leg, command, commandDone)
		if result.lastEventNumber == 0 {
			t.Fatal("A DescribeHarness result named no buffered report.")
		}
		described = max(described, result.lastEventNumber)
	}
	// A retried command can name a report committed before this stream.
	// The runner replays only the suffix above the Welcome mark.
	if described > leg.observe().mark {
		waitForAck(t, leg, described)
	}
	return described
}

// waitForFreshAgentStarts waits for the last AgentStarts report of a leg above
// a number and requires HarnessesFound and Facts directly below it.
func waitForFreshAgentStarts(t *testing.T, leg *relayLeg, after uint64) uint64 {
	t.Helper()
	var inventory uint64
	waitFor(t, 20*time.Second, "the fresh AgentStarts report of the approved stream", func() bool {
		inventory = 0
		for _, report := range leg.observeSprintFive().reports {
			if report.kind == "agent_starts" && report.stage == "received" && report.number > after {
				inventory = report.number
			}
		}
		return inventory != 0
	})
	trace := leg.observe()
	kinds := map[uint64]reportDelivery{}
	for i, number := range trace.events {
		kinds[number] = trace.reports[i]
	}
	if inventory < after+3 || kinds[inventory-2] != (reportDelivery{facts: true}) ||
		kinds[inventory-1] != (reportDelivery{harnesses: true}) || kinds[inventory] != (reportDelivery{}) {
		t.Fatalf("The approved stream did not send Facts, HarnessesFound and AgentStarts in order before %d.", inventory)
	}
	return inventory
}

func writePairedReceipt(t *testing.T, opts runnertest.Options, id, raw string) {
	t.Helper()
	withClosedRunnerDB(t, opts, true, func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket([]byte("receipts")).Put([]byte(id), []byte(raw))
		})
	})
}

func testPairedZeroReceipt(t *testing.T) {
	t.Helper()
	f := newCommandFixture(t, relayControls{})
	id, expiry := newPairedID(), time.Now().UTC().Add(time.Hour)
	writePairedReceipt(t, f.opts, id, fmt.Sprintf(
		`{"version":2,"expires_at":%q,"state":"finished","standing":false,"last_event_number":0,"result":"AQ=="}`,
		expiry.Format(time.RFC3339Nano)))
	seedDispatchedScan(t, f, id, expiry)
	run, leg := f.startApproved(t, 0)
	retry := waitForCommand(t, leg, scanAction, 0)
	if retry.id != id || retry.attempt != 2 || waitForResult(t, leg, retry, commandDone).lastEventNumber != 0 {
		t.Fatal("The explicit zero receipt did not replay its original result at attempt 2.")
	}
	waitForStoredResult(t, f.db, retry, "done")
	run.stop(t)
	f.probe.requireRuns(t, 1)
}

func testPairedDamagedReceipt(t *testing.T, watermark string) {
	t.Helper()
	f := newCommandFixture(t, relayControls{})
	id := newPairedID()
	writePairedReceipt(t, f.opts, id, fmt.Sprintf(
		`{"version":2,"expires_at":%q,"state":"finished","standing":false,"result":"AQ=="%s}`,
		time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano), watermark))
	filename := filepath.Join(f.opts.StateDir, "runner.db")
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	startRunner(t, f.opts).expectCleanExit(t)
	requireSingleHistoryStop(t, f.opts.Stderr.(*diagnostics), "store_failed")
	after, err := os.ReadFile(filename)
	if len(f.relay.legs) != 0 || err != nil || !bytes.Equal(before, after) {
		t.Fatal("A damaged receipt did not stop the runner before dial or preserve its bytes.")
	}
}
