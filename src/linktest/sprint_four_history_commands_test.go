package linktest

import (
	"context"
	"encoding/binary"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	failedHistoryScan    = webv1.FailedClientRequestKind_FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES
	failedHistoryRestart = webv1.FailedClientRequestKind_FAILED_CLIENT_REQUEST_KIND_RESTART
)

func TestServerAuthorityOnHistoryCommands(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	t.Run("H3", parallel(testHistoryScans))
	t.Run("H4", parallel(testHistoryRestart))
	t.Run("H5", parallel(testHistoryFolderOperations))
	t.Run("H8", func(t *testing.T) {
		t.Parallel()
		t.Run("LostWelcome", func(t *testing.T) { t.Parallel(); testHistoryLostWelcome(t, false) })
		t.Run("WithPendingSetState", func(t *testing.T) { t.Parallel(); testHistoryLostWelcome(t, true) })
	})
	t.Run("H13", func(t *testing.T) {
		t.Parallel()
		t.Run("WaitingResult", parallel(testHistoryWaitingResult))
		t.Run("PendingRun", parallel(testHistoryPendingRun))
	})
}

// historyResultDrop binds the drop to the first delivery seen before the
// original client can answer. It ignores those identifiers after the cut.
type historyResultDrop struct {
	action        string
	original      string
	standing      string
	trackStanding atomic.Bool
	disabled      atomic.Bool
	mu            sync.Mutex
}

func (d *historyResultDrop) capture(reply *linkv1.OpenResponse) {
	command := reply.GetCommand()
	if command == nil || d.disabled.Load() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.original == "" &&
		((d.action == scanAction && command.GetScanHarnesses() != nil) ||
			(d.action == restartAction && command.GetRestart() != nil)) {
		d.original = command.GetId()
	}
	if d.trackStanding.Load() && d.standing == "" && command.GetSetState() != nil {
		d.standing = command.GetId()
	}
}

func (d *historyResultDrop) drop(result noticeResult) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.disabled.Load() && result.id != "" && (result.id == d.original || result.id == d.standing)
}

type queuedHistoryScan struct {
	id  string
	seq int64
}

func queueHistoryScan(t *testing.T, f *commandFixture, first commandDelivery) queuedHistoryScan {
	t.Helper()
	requestScan(t, f)
	requireUnclaimedScan(t, f, first)
	var queued queuedHistoryScan
	if f.db.QueryRow(t.Context(), `
SELECT id, seq FROM link_commands
WHERE machine_id=$1 AND action='scan_harnesses' AND id<>$2`, f.id, first.id).Scan(&queued.id, &queued.seq) != nil {
		t.Fatal("Could not read the queued scan by machine and command.")
	}
	if firstSeq := scalar[int64](t, f.db, "SELECT seq FROM link_commands WHERE id=$1", first.id); queued.seq <= firstSeq {
		t.Fatal("The queued scan did not keep the order in which it was requested.")
	}
	return queued
}

func (q queuedHistoryScan) requireWaiting(t *testing.T, f *commandFixture) {
	t.Helper()
	requireHistoryPending(t, f, q.id, false)
	if !scalar[bool](t, f.db, `
SELECT seq=$2 AND NOT dispatched AND sent_stream_id IS NULL
FROM link_commands WHERE id=$1 AND machine_id=$3`, q.id, q.seq, f.id) {
		t.Fatal("The scan lost its queue position or acquired an attempt before release.")
	}
}

func (q queuedHistoryScan) requireDone(t *testing.T, f *commandFixture, leg *relayLeg) commandDelivery {
	t.Helper()
	scan := waitForCommand(t, leg, scanAction, 0)
	if scan.id != q.id || scan.attempt != 1 ||
		scalar[int64](t, f.db, "SELECT seq FROM link_commands WHERE id=$1 AND machine_id=$2", q.id, f.id) != q.seq {
		t.Fatal("Recovery replaced the queued scan or changed its sequence or first attempt.")
	}
	waitForResult(t, leg, scan, commandDone)
	waitForStoredResult(t, f.db, scan, "done")
	return scan
}

func requireHistoryPending(t *testing.T, f *commandFixture, id string, handed bool) {
	t.Helper()
	if !scalar[bool](t, f.db, `
SELECT handoff_started=$3 AND outcome IS NULL AND finished_at IS NULL
    AND staged_outcome IS NULL AND staged_event_number IS NULL AND payload IS NOT NULL
FROM link_commands WHERE machine_id=$1 AND id=$2`, f.id, id, handed) {
		t.Fatalf("The command did not remain result-free with handoff recorded as %t.", handed)
	}
}

func saveAcknowledgedHistory(t *testing.T, f *commandFixture) ([]byte, uint64) {
	t.Helper()
	run, leg := f.startApproved(t, 0)
	baseline := drainPairedInventory(t, f, leg, "1.0.0")
	stopHistoryClient(t, f, run, leg)
	next, retained, acknowledged := readClosedHistory(t, f.opts)
	if baseline == 0 || next != baseline+1 || acknowledged != baseline || len(retained) != 0 {
		t.Fatal("The stopped fixture did not save exactly the acknowledged history.")
	}
	return saveHistory(t, f.opts), baseline
}

func advanceHistoryClient(t *testing.T, f *commandFixture, baseline uint64, exit int) (*runningClient, *relayLeg, uint64) {
	t.Helper()
	f.probe.setVersion(t, "2.0.0")
	run := startClientExpecting(t, f.opts, exit)
	leg := receive(t, f.relay.legs, "the client that advances beyond the saved history")
	through := waitForFreshHistoryReports(t, f, leg, baseline+1, "2.0.0")
	return run, leg, through
}

func requireHistoryResult(t *testing.T, f *commandFixture, id string, outcome string) time.Time {
	t.Helper()
	var at time.Time
	waitFor(t, 8*time.Second, "the keyed terminal "+outcome+" command", func() bool {
		if !scalar[bool](t, f.db, `
SELECT outcome IS NOT DISTINCT FROM $3 AND finished_at IS NOT NULL AND payload IS NULL
    AND staged_outcome IS NULL AND staged_event_number IS NULL
FROM link_commands WHERE machine_id=$1 AND id=$2`, f.id, id, outcome) {
			return false
		}
		at = scalar[time.Time](t, f.db, "SELECT finished_at FROM link_commands WHERE machine_id=$1 AND id=$2", f.id, id)
		return true
	})
	return at
}

func requireNoHistoryRedelivery(t *testing.T, leg *relayLeg, id string) {
	t.Helper()
	if slices.ContainsFunc(leg.observe().sends, func(send frameSend) bool {
		return (send.kind == "command" || send.kind == "upstream_command") && send.commandID == id
	}) {
		t.Fatal("The restored command was offered again.")
	}
}

type historyMachineWatch = connect.ServerStreamForClient[webv1.WatchClientsResponse]

func startHistoryMachineWatch(t *testing.T, f *commandFixture) *historyMachineWatch {
	t.Helper()
	watch := pairedMachineWatch(t, f.page)
	if watch.Receive() {
		for _, row := range watch.Msg().GetAll().GetClients() {
			if row.GetId() == f.id && len(row.GetFailedRequests()) == 0 {
				return watch
			}
		}
	}
	t.Fatal("The pre-reset watch did not start with a snapshot of the machine and an empty failure list.")
	return nil
}

func waitHistoryMachineSaved(t *testing.T, watch *historyMachineWatch, id string, match func(*webv1.Client) bool) *webv1.Client {
	t.Helper()
	for watch.Receive() {
		row := watch.Msg().GetSaved()
		if row.GetId() == id && match(row) {
			return row
		}
	}
	t.Fatalf("The machine watch ended before the expected saved update (%s).", connect.CodeOf(watch.Err()))
	return nil
}

func requireHistoryFailure(t *testing.T, row *webv1.Client, id string, kind webv1.FailedClientRequestKind, at time.Time) {
	t.Helper()
	entries := row.GetFailedRequests()
	if len(entries) != 1 || entries[0].GetId() != id || entries[0].GetKind() != kind ||
		entries[0].GetFailedAt() == nil || !entries[0].GetFailedAt().AsTime().Equal(at) {
		t.Fatal("The machine did not expose exactly the original failure identifier, kind and terminal time.")
	}
}

func waitForHistoryFailure(t *testing.T, f *commandFixture, watch *historyMachineWatch, id string, kind webv1.FailedClientRequestKind) time.Time {
	t.Helper()
	at := requireHistoryResult(t, f, id, "history_restored")
	row := waitHistoryMachineSaved(t, watch, f.id, func(row *webv1.Client) bool {
		return len(row.GetFailedRequests()) > 0
	})
	requireHistoryFailure(t, row, id, kind, at)
	return at
}

func waitForEmptyHistoryFailures(t *testing.T, f *commandFixture, watch *historyMachineWatch) {
	t.Helper()
	waitHistoryMachineSaved(t, watch, f.id, func(row *webv1.Client) bool {
		if len(row.GetFailedRequests()) != 0 {
			t.Fatal("The reset published a failed request for a known result or a folder operation.")
		}
		return row.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE && row.GetVersion() == f.opts.Version
	})
}

func testHistoryScans(t *testing.T) {
	drop := historyResultDrop{action: scanAction}
	var holdRetry atomic.Bool
	retryHeld, retryReleased := make(chan string, 1), make(chan struct{})
	releaseRetry := sync.OnceFunc(func() { close(retryReleased) })
	defer releaseRetry()
	f := newCommandFixture(t, relayControls{
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			drop.capture(reply)
			cmd := reply.GetCommand()
			if cmd.GetScanHarnesses() != nil && holdRetry.Swap(false) {
				retryHeld <- cmd.GetId()
				select {
				case <-retryReleased:
				case <-ctx.Done():
					return false
				}
			}
			return true
		},
		dropResult: drop.drop,
	})
	saved, baseline := saveAcknowledgedHistory(t, f)
	run, original, through := advanceHistoryClient(t, f, baseline, 0)
	f.probe.arm(t)
	requestScan(t, f)
	first := waitForCommand(t, original, scanAction, 0)
	f.probe.heldPID(t)
	queued := queueHistoryScan(t, f, first)
	stopHistoryClient(t, f, run, original)
	drop.disabled.Store(true)
	requireHistoryPending(t, f, first.id, true)
	queued.requireWaiting(t, f)
	if mark(t, f.db, f.id) != through {
		t.Fatal("The blocked scan advanced the server's history.")
	}

	watch := startHistoryMachineWatch(t, f)
	restoreHistory(t, f.opts, saved)
	f.probe.setVersion(t, "3.0.0")
	run = startClient(t, f.opts)
	recovered := receive(t, f.relay.legs, "the restored scan client to connect")
	failedAt := waitForHistoryFailure(t, f, watch, first.id, failedHistoryScan)
	queued.requireDone(t, f, recovered)
	waitForFreshHistoryReports(t, f, recovered, through+1, "3.0.0")
	through = mark(t, f.db, f.id)
	waitForAck(t, recovered, through)
	waitForClientToProcessReplies(t, recovered)
	f.probe.setVersion(t, "4.0.0")
	recovered.cut()
	joinHistoryLeg(t, recovered)
	requireNoHistoryRedelivery(t, recovered, first.id)

	reconnected := receive(t, f.relay.legs, "the extra reconnect after the queued scan")
	waitForFreshHistoryReports(t, f, reconnected, through+1, "4.0.0")
	row := waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	requireHistoryFailure(t, row, first.id, failedHistoryScan, failedAt)
	row = waitHistoryMachineSaved(t, watch, f.id, func(row *webv1.Client) bool {
		return row.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE &&
			slices.ContainsFunc(row.GetHarnesses(), func(h *webv1.InstalledHarness) bool { return h.GetVersion() == "4.0.0" })
	})
	requireHistoryFailure(t, row, first.id, failedHistoryScan, failedAt)

	holdRetry.Store(true)
	requestScan(t, f)
	retryID := receive(t, retryHeld, "the later scan to reach the relay gate")
	if retryID == first.id || retryID == queued.id {
		t.Fatal("The later scan reused a command identifier.")
	}
	waitHistoryMachineSaved(t, watch, f.id, func(row *webv1.Client) bool { return len(row.GetFailedRequests()) == 0 })
	requireHistoryPending(t, f, retryID, true)
	releaseRetry()
	later := waitForCommand(t, reconnected, scanAction, 0)
	if later.id != retryID {
		t.Fatal("The released scan did not match the pending retry.")
	}
	waitForResult(t, reconnected, later, commandDone)
	waitForStoredResult(t, f.db, later, "done")
	stopHistoryClient(t, f, run, reconnected)
	requireNoHistoryRedelivery(t, reconnected, first.id)
}

func testHistoryRestart(t *testing.T) {
	drop := historyResultDrop{action: restartAction}
	f := newCommandFixture(t, relayControls{
		beforeReply: func(_ context.Context, reply *linkv1.OpenResponse) bool {
			drop.capture(reply)
			return true
		},
		dropResult: drop.drop,
	})
	saved, baseline := saveAcknowledgedHistory(t, f)
	run, original, through := advanceHistoryClient(t, f, baseline, 75)
	requestRestart(t, f)
	restart := waitForCommand(t, original, restartAction, 0)
	waitForResult(t, original, restart, commandDone)
	run.expectExit(t, 75)
	joinHistoryLeg(t, original)
	waitHistoryDisconnect(t, f)
	drop.disabled.Store(true)
	requirePending(t, f.db, restart)
	requireHistoryPending(t, f, restart.id, true)
	requireReceipt(t, f.opts, restart, commandDone)

	watch := startHistoryMachineWatch(t, f)
	restoreHistory(t, f.opts, saved)
	f.probe.setVersion(t, "3.0.0")
	run = startClient(t, f.opts)
	recovered := receive(t, f.relay.legs, "the restored restart client to connect")
	waitForHistoryFailure(t, f, watch, restart.id, failedHistoryRestart)
	waitForFreshHistoryReports(t, f, recovered, through+1, "3.0.0")
	requestScan(t, f)
	scan := waitForCommand(t, recovered, scanAction, 0)
	waitForResult(t, recovered, scan, commandDone)
	waitForStoredResult(t, f.db, scan, "done")
	stopHistoryClient(t, f, run, recovered)
	requireNoHistoryRedelivery(t, recovered, restart.id)
}

const stagedHistoryOutcome = "interrupted"

// historyScanResult changes the outcome of the original scan on the wire.
// The real client still writes the report and supplies the attempt and watermark.
type historyScanResult struct {
	scanID atomic.Pointer[string]
}

func (r *historyScanResult) capture(_ context.Context, reply *linkv1.OpenResponse) bool {
	cmd := reply.GetCommand()
	if cmd.GetScanHarnesses() != nil {
		id := cmd.GetId()
		r.scanID.CompareAndSwap(nil, &id)
	}
	return true
}

func (r *historyScanResult) interrupt(result *linkv1.CommandResult) {
	if id := r.scanID.Load(); id != nil && result.GetCommandId() == *id &&
		result.GetAttempt() == 1 && result.GetOutcome() == commandDone {
		result.Outcome = linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED
	}
}

func stageHistoryScan(t *testing.T, f *commandFixture, leg *relayLeg, baseline uint64) commandDelivery {
	t.Helper()
	requestScan(t, f)
	scan := waitForCommand(t, leg, scanAction, 0)
	result := waitForResult(t, leg, scan, commandDone)
	if result.lastEventNumber != baseline+1 {
		t.Fatal("The scan did not name the first event held above the committed mark.")
	}
	waitFor(t, 5*time.Second, "the scan to stage its known outcome behind the held event", func() bool {
		return scalar[bool](t, f.db, `
SELECT handoff_started AND dispatched AND outcome IS NULL AND finished_at IS NULL
    AND staged_outcome IS NOT DISTINCT FROM $4 AND staged_event_number IS NOT DISTINCT FROM $3
FROM link_commands WHERE machine_id=$1 AND id=$2 AND attempt=$5`, f.id, scan.id, baseline+1, stagedHistoryOutcome, scan.attempt)
	})
	if mark(t, f.db, f.id) != baseline {
		t.Fatal("The held event reached the server before reset.")
	}
	return scan
}

func requireStagedHistoryOutcome(t *testing.T, f *commandFixture, scan commandDelivery, baseline uint64) {
	t.Helper()
	if !scalar[bool](t, f.db, `
SELECT outcome IS NOT DISTINCT FROM $4 AND finished_at IS NOT NULL AND payload IS NULL
    AND staged_outcome IS NULL AND staged_event_number IS NULL
FROM link_commands WHERE machine_id=$1 AND id=$2 AND attempt=$3`, f.id, scan.id, scan.attempt, stagedHistoryOutcome) {
		t.Fatal("Reset did not settle the staged scan as interrupted before releasing the held report.")
	}
	if mark(t, f.db, f.id) != baseline {
		t.Fatal("A report advanced the mark before the staged scan's settlement was checked.")
	}
}

func testHistoryFolderOperations(t *testing.T) {
	firstRoot, _, _ := gitCheckout(t)
	secondRoot, _, _ := gitCheckout(t)
	var holdFrom atomic.Uint64
	var secondID atomic.Pointer[string]
	holdScan, holdFolder := make(chan struct{}), make(chan struct{})
	releaseScan := sync.OnceFunc(func() { close(holdScan) })
	releaseFolder := sync.OnceFunc(func() { close(holdFolder) })
	defer releaseScan()
	defer releaseFolder()
	var staged historyScanResult
	f := newProjectFixture(t, servertest.Options{}, relayControls{
		beforeReply:   staged.capture,
		observeResult: staged.interrupt,
		holdEvent: func(number uint64) <-chan struct{} {
			if first := holdFrom.Load(); first != 0 && number >= first {
				return holdScan
			}
			return nil
		},
		holdReport: func(report reportDelivery) <-chan struct{} {
			if target := secondID.Load(); target != nil && report.folder.commandID == *target {
				return holdFolder
			}
			return nil
		},
	})
	saved, baseline := saveAcknowledgedHistory(t, &f.commandFixture)
	inspection := make(chan inspectedFolder, 1)
	f.opts.OnFolderInspectionStart = func(ctx context.Context, operationID, commandID string) {
		select {
		case inspection <- inspectedFolder{operationID, commandID}:
		case <-ctx.Done():
		}
		<-ctx.Done()
	}
	run, original, through := advanceHistoryClient(t, &f.commandFixture, baseline, 0)
	holdFrom.Store(through + 1)
	scan := stageHistoryScan(t, &f.commandFixture, original, through)

	const firstKey, secondKey = "restored-first-folder", "restored-second-folder"
	firstStarted := time.Now()
	firstCall := beginAdd(t, f.projects, f.id, firstKey, firstRoot)
	first := waitProjectOperation(t, f.db, firstKey)
	requireProjectCommand(t, first, waitForCommand(t, original, folderAction, 0))
	if got := receive(t, inspection, "the first keyed inspection to stop before its report"); got != (inspectedFolder{first.id, first.command}) {
		t.Fatal("The wrong folder inspection was held.")
	}
	secondCall := beginAdd(t, f.projects, f.id, secondKey, secondRoot)
	second := waitProjectOperation(t, f.db, secondKey)
	requireOpenProject(t, first)
	requireOpenProject(t, second)
	stopHistoryClient(t, &f.commandFixture, run, original)
	requireHistoryPending(t, &f.commandFixture, first.command, true)
	requireHistoryPending(t, &f.commandFixture, second.command, false)
	if slices.ContainsFunc(original.observe().reports, func(report reportDelivery) bool { return report.folder.commandID == first.command }) {
		t.Fatal("The held first inspection produced a report before the cut.")
	}
	secondID.Store(&second.command)

	watch := startHistoryMachineWatch(t, &f.commandFixture)
	restoreHistory(t, f.opts, saved)
	f.opts.OnFolderInspectionStart = nil
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		select {
		case <-holdScan:
		case <-ctx.Done():
		}
	}
	f.opts.Version = "0.1.0-linktest"
	f.probe.setVersion(t, "3.0.0")
	run = startClient(t, f.opts)
	recovered := receive(t, f.relay.legs, "the restored folder client to connect")
	waitForWelcome(t, recovered)
	requireStagedHistoryOutcome(t, &f.commandFixture, scan, through)
	holdFrom.Store(0)
	releaseScan()
	requireHistoryResult(t, &f.commandFixture, first.command, "history_restored")
	requireAddRefusal(t, finishAdd(t, firstCall), connect.CodeDeadlineExceeded, "The machine did not answer the folder request.")
	if time.Since(firstStarted) >= 25*time.Second {
		t.Fatal("The first Add did not return before its ordinary wait limit.")
	}
	failed := readProjectOperation(t, f.db, firstKey)
	if failed.id != first.id || failed.command != first.command || failed.state != "failed" ||
		failed.failure != "no_answer" || failed.reply != nil {
		t.Fatal("Reset did not store the original folder operation's no-answer failure.")
	}

	requireProjectCommand(t, second, waitForCommand(t, recovered, folderAction, 0))
	waitForPairedFolderReport(t, recovered, second)
	requireOpenProject(t, readProjectOperation(t, f.db, secondKey))
	requireProjectRows(t, f.db, 0)
	requireProjectSaveCount(t, f.db, 0)
	releaseFolder()
	requireAddReply(t, finishAdd(t, secondCall), f.id, secondRoot)
	succeeded := readProjectOperation(t, f.db, secondKey)
	if succeeded.id != second.id || succeeded.command != second.command || succeeded.state != "succeeded" || len(succeeded.reply) == 0 {
		t.Fatal("The surviving folder command did not settle its original operation.")
	}
	requireProjectRows(t, f.db, 1)
	requireProjectSaveCount(t, f.db, 1)
	waitForFreshHistoryReports(t, &f.commandFixture, recovered, through+1, "3.0.0")
	waitForEmptyHistoryFailures(t, &f.commandFixture, watch)
	stopHistoryClient(t, &f.commandFixture, run, recovered)
	requireNoHistoryRedelivery(t, recovered, first.command)
	requireNoHistoryRedelivery(t, recovered, scan.id)
}

// lostHistoryWelcome holds one reply after admission has already committed.
type lostHistoryWelcome struct {
	armed   atomic.Bool
	arrived chan uint64
	drop    chan struct{}
}

func newLostHistoryWelcome() *lostHistoryWelcome {
	return &lostHistoryWelcome{arrived: make(chan uint64, 1), drop: make(chan struct{})}
}

func (g *lostHistoryWelcome) beforeReply(ctx context.Context, reply *linkv1.OpenResponse) bool {
	welcome := reply.GetWelcome()
	if welcome == nil || !g.armed.Swap(false) {
		return true
	}
	g.arrived <- welcome.GetLastEventNumber()
	select {
	case <-g.drop:
	case <-ctx.Done():
	}
	return false
}

func (g *lostHistoryWelcome) wait(t *testing.T, f *commandFixture, leg *relayLeg) uint64 {
	t.Helper()
	select {
	case number := <-g.arrived:
		f.relay.blockNew.Store(true)
		select {
		case <-leg.done:
			t.Fatal("The first restored leg closed before its Welcome could be held.")
		default:
			return number
		}
	case <-leg.done:
		t.Fatal("The first restored leg closed without a Welcome.")
	case <-time.After(fixtureWait(t, 15*time.Second)):
		t.Fatal("The first restored leg did not reach its Welcome.")
	}
	return 0
}

func (g *lostHistoryWelcome) cut(t *testing.T, f *commandFixture, leg *relayLeg) {
	t.Helper()
	close(g.drop)
	joinHistoryLeg(t, leg)
	receive(t, leg.repliesDone, "the lost leg's upstream reader to stop")
	waitHistoryDisconnect(t, f)
	trace := leg.observe()
	if trace.welcomed || trace.heartbeats != 0 || slices.ContainsFunc(trace.sends, isHistoryClientFrame) {
		t.Fatal("The lost Welcome crossed downstream or a post-Welcome frame crossed upstream.")
	}
}

func isHistoryClientFrame(send frameSend) bool {
	return send.kind == "event" || send.kind == "result" || send.kind == "heartbeat"
}

func testHistoryLostWelcome(t *testing.T, withStanding bool) {
	drop := historyResultDrop{action: scanAction}
	lost := newLostHistoryWelcome()
	f := newCommandFixture(t, relayControls{
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			drop.capture(reply)
			return lost.beforeReply(ctx, reply)
		},
		dropResult: drop.drop,
		// The observer enables the relay's per-leg upstream trace.
		observeUpstreamReply: func(*linkv1.OpenResponse) {},
	})
	saved, baseline := saveAcknowledgedHistory(t, f)
	run, original, through := advanceHistoryClient(t, f, baseline, 0)
	f.probe.arm(t)
	requestScan(t, f)
	first := waitForCommand(t, original, scanAction, 0)
	f.probe.heldPID(t)
	queued := queueHistoryScan(t, f, first)
	var standing commandDelivery
	if withStanding {
		drop.trackStanding.Store(true)
		if _, err := f.page.RenameClient(t.Context(), connect.NewRequest(&webv1.RenameClientRequest{
			Id: f.id, Name: "Restored standing fixture",
		})); err != nil {
			t.Fatal("Could not queue the independent standing change.")
		}
		standing = waitForCommand(t, original, stateAction, 0)
		waitForResult(t, original, standing, commandDone)
	}
	stopHistoryClient(t, f, run, original)
	drop.disabled.Store(true)
	requireHistoryPending(t, f, first.id, true)
	queued.requireWaiting(t, f)
	if withStanding {
		requirePending(t, f.db, standing)
	}

	watch := startHistoryMachineWatch(t, f)
	restoreHistory(t, f.opts, saved)
	lost.armed.Store(true)
	entered, released := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	defer release()
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		select {
		case entered <- struct{}{}:
		case <-ctx.Done():
			return
		}
		select {
		case <-released:
		case <-ctx.Done():
		}
	}
	f.opts.Version = "0.1.0-linktest"
	f.probe.setVersion(t, "3.0.0")
	run = startClient(t, f.opts)
	firstReset := receive(t, f.relay.legs, "the first reset leg")
	if number := lost.wait(t, f, firstReset); number != through {
		t.Fatal("The first reset Welcome did not carry the original server mark.")
	}
	failedAt := waitForHistoryFailure(t, f, watch, first.id, failedHistoryScan)
	if withStanding {
		// The rename is sequenced after the queued scan. A writer that ignores
		// the fence will already have offered the scan when this SetState arrives.
		waitForHistoryStandingOffer(t, firstReset, standing.id)
		waitFor(t, 5*time.Second, "the reset stream to commit the standing delivery", func() bool {
			return scalar[bool](t, f.db, `
SELECT outcome IS NULL AND dispatched AND attempt=$2
FROM link_commands WHERE machine_id=$3 AND id=$1`, standing.id, standing.attempt+1, f.id)
		})
	}
	queued.requireWaiting(t, f)
	lost.cut(t, f, firstReset)
	queued.requireWaiting(t, f)
	requireHistoryStandingOnly(t, firstReset, standing.id)
	if withStanding {
		if !scalar[bool](t, f.db, `
SELECT outcome IS NULL AND payload IS NOT NULL AND dispatched AND attempt=$2
FROM link_commands WHERE machine_id=$3 AND id=$1`, standing.id, standing.attempt+1, f.id) {
			t.Fatal("The lost reset did not preserve the pending standing command.")
		}
	}

	f.relay.blockNew.Store(false)
	retry := receive(t, f.relay.legs, "the same client process to retry the lost Welcome")
	retryWelcome := waitForWelcome(t, retry)
	if retryWelcome.hello != firstReset.observe().hello || retryWelcome.mark != through {
		t.Fatal("The redial did not receive the same run, boundary and committed mark.")
	}
	receive(t, entered, "the retried client to hold after durable adoption")
	if withStanding {
		waitForHistoryStandingOffer(t, retry, standing.id)
	}
	queued.requireWaiting(t, f)
	if slices.ContainsFunc(retry.observe().sends, isHistoryClientFrame) {
		t.Fatal("The client sent a frame before returning from its adoption checkpoint.")
	}
	requireHistoryStandingOnly(t, retry, standing.id)
	release()
	queued.requireDone(t, f, retry)
	if withStanding {
		resent := waitForCommand(t, retry, stateAction, 0)
		if resent.id != standing.id || resent.attempt != standing.attempt+2 {
			t.Fatal("The standing command was not retried with its original identifier.")
		}
		waitForStoredResult(t, f.db, resent, "done")
	}
	sends := retry.observe().sends
	firstFrame := slices.IndexFunc(sends, isHistoryClientFrame)
	offer := slices.IndexFunc(sends, func(send frameSend) bool {
		return send.kind == "upstream_command" && send.commandID == queued.id
	})
	downstream := slices.IndexFunc(sends, func(send frameSend) bool {
		return send.kind == "command" && send.commandID == queued.id
	})
	if firstFrame < 0 || offer <= firstFrame || downstream <= offer {
		t.Fatal("The original queued scan must arrive upstream after the first client frame and before downstream delivery.")
	}
	waitForFreshHistoryReports(t, f, retry, through+1, "3.0.0")
	row := waitHistoryMachineSaved(t, watch, f.id, func(row *webv1.Client) bool {
		requireHistoryFailure(t, row, first.id, failedHistoryScan, failedAt)
		return row.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE && row.GetVersion() == f.opts.Version
	})
	requireHistoryFailure(t, row, first.id, failedHistoryScan, failedAt)
	if finalAt := requireHistoryResult(t, f, first.id, "history_restored"); !finalAt.Equal(failedAt) {
		t.Fatal("The retry rewrote the original failure time.")
	}
	stopHistoryClient(t, f, run, retry)
	requireNoHistoryRedelivery(t, retry, first.id)
}

func requireHistoryStandingOnly(t *testing.T, leg *relayLeg, standingID string) {
	t.Helper()
	if slices.ContainsFunc(leg.observe().sends, func(send frameSend) bool {
		return send.kind == "upstream_command" && (standingID == "" || send.commandID != standingID)
	}) {
		t.Fatal("The reset stream offered a command other than the pending SetState before the client's first frame.")
	}
}

func waitForHistoryStandingOffer(t *testing.T, leg *relayLeg, id string) {
	t.Helper()
	waitFor(t, 5*time.Second, "the allowed SetState to reach the reset leg before a client frame", func() bool {
		return slices.ContainsFunc(leg.observe().sends, func(send frameSend) bool {
			return send.kind == "upstream_command" && send.commandID == id
		})
	})
}

// saveHistoryAtMark makes a closed copy of the acknowledged prefix before a
// scan is requested. The live process has since acknowledged fresh reports;
// those reports left no events in the prefix and created no command receipt.
func saveHistoryAtMark(t *testing.T, f *commandFixture, saved []byte, through uint64) []byte {
	t.Helper()
	checkpoint := f.opts
	checkpoint.StateDir = t.TempDir()
	restoreHistory(t, checkpoint, saved)
	withClosedClientDB(t, checkpoint, true, func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket([]byte("meta")).Put([]byte("next"), binary.BigEndian.AppendUint64(nil, through+1))
		})
	})
	next, retained, acknowledged := readClosedHistory(t, checkpoint)
	if next != through+1 || acknowledged != through || len(retained) != 0 {
		t.Fatal("The closed checkpoint did not end at exactly the acknowledged mark.")
	}
	return saveHistory(t, checkpoint)
}

func testHistoryWaitingResult(t *testing.T) {
	var holdFrom atomic.Uint64
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	lost := newLostHistoryWelcome()
	var staged historyScanResult
	f := newCommandFixture(t, relayControls{
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			staged.capture(ctx, reply)
			return lost.beforeReply(ctx, reply)
		},
		observeResult: staged.interrupt,
		holdEvent: func(number uint64) <-chan struct{} {
			if first := holdFrom.Load(); first != 0 && number >= first {
				return hold
			}
			return nil
		},
	})
	saved, baseline := saveAcknowledgedHistory(t, f)
	run, original, through := advanceHistoryClient(t, f, baseline, 0)
	saved = saveHistoryAtMark(t, f, saved, through)
	holdFrom.Store(through + 1)
	scan := stageHistoryScan(t, f, original, through)
	stopHistoryClient(t, f, run, original)
	requireHistoryReadyAt(t, f, original.observe().hello.runID)
	if mark(t, f.db, f.id) != through {
		t.Fatal("The waiting result setup changed the committed mark.")
	}
	watch := startHistoryMachineWatch(t, f)
	run, firstReset := startHistoryAtEqualMark(t, f, lost, saved, through)
	requireStagedHistoryOutcome(t, f, scan, through)
	requireHistoryReadyAt(t, f, firstReset.observe().hello.runID)
	holdFrom.Store(0)
	release()
	retry := retryHistoryAtEqualMark(t, f, lost, firstReset, through)
	waitForFreshHistoryReports(t, f, retry, through+1, "3.0.0")
	waitForEmptyHistoryFailures(t, f, watch)
	stopHistoryClient(t, f, run, retry)
	requireNoHistoryRedelivery(t, firstReset, scan.id)
	requireNoHistoryRedelivery(t, retry, scan.id)
}

func testHistoryPendingRun(t *testing.T) {
	drop := historyResultDrop{action: scanAction}
	lost := newLostHistoryWelcome()
	f := newCommandFixture(t, relayControls{
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			drop.capture(reply)
			return lost.beforeReply(ctx, reply)
		},
		dropResult: drop.drop,
		// The observer enables the relay's per-leg upstream trace.
		observeUpstreamReply: func(*linkv1.OpenResponse) {},
	})
	saved, baseline := saveAcknowledgedHistory(t, f)
	run, original, through := advanceHistoryClient(t, f, baseline, 0)
	saved = saveHistoryAtMark(t, f, saved, through)
	f.probe.arm(t)
	requestScan(t, f)
	scan := waitForCommand(t, original, scanAction, 0)
	f.probe.heldPID(t)
	queued := queueHistoryScan(t, f, scan)
	stopHistoryClient(t, f, run, original)
	drop.disabled.Store(true)
	requireHistoryPending(t, f, scan.id, true)

	script := pairedScript{server: f.server, opts: f.opts, id: f.id, db: f.db}
	pending := newPairedID()
	prior := script.attempt(t, pending, through+3)
	requirePairedWelcome(t, prior, through)
	script.requireRun(t, pending, original.observe().hello.runID, through+2)
	_ = prior.CloseRequest()
	_ = prior.CloseResponse()
	waitHistoryDisconnect(t, f)
	requireHistoryPending(t, f, scan.id, true)
	queued.requireWaiting(t, f)
	if mark(t, f.db, f.id) != through || !scalar[bool](t, f.db, `
SELECT NOT EXISTS (SELECT FROM link_commands WHERE machine_id=$1 AND staged_event_number IS NOT NULL)`, f.id) {
		t.Fatal("The pending-run setup introduced an additional reset trigger.")
	}

	if _, err := f.page.RenameClient(t.Context(), connect.NewRequest(&webv1.RenameClientRequest{
		Id: f.id, Name: "Equal-mark standing fixture",
	})); err != nil {
		t.Fatal("Could not queue the standing change for the equal-mark writer turn.")
	}
	standingID := scalar[string](t, f.db, `
SELECT id FROM link_commands
WHERE machine_id=$1 AND action='set_state' AND outcome IS NULL AND seq>$2`, f.id, queued.seq)
	watch := startHistoryMachineWatch(t, f)
	run, firstReset := startHistoryAtEqualMark(t, f, lost, saved, through)
	failedAt := waitForHistoryFailure(t, f, watch, scan.id, failedHistoryScan)
	restored := firstReset.observe().hello
	if restored.runID == pending || restored.first != through+1 {
		t.Fatal("The restored client did not announce its own boundary below the pending run.")
	}
	script.requireRun(t, restored.runID, restored.runID, through)
	// The later SetState proves the writer has already had a turn at the earlier scan.
	waitForHistoryStandingOffer(t, firstReset, standingID)
	queued.requireWaiting(t, f)
	requireHistoryStandingOnly(t, firstReset, standingID)
	retry := retryHistoryAtEqualMark(t, f, lost, firstReset, through)
	requireHistoryStandingOnly(t, firstReset, standingID)
	script.requireRun(t, restored.runID, restored.runID, through)
	waitForFreshHistoryReports(t, f, retry, through+1, "3.0.0")
	completed := queued.requireDone(t, f, retry)
	sends := retry.observe().sends
	firstFrame := slices.IndexFunc(sends, isHistoryClientFrame)
	result := slices.IndexFunc(sends, func(send frameSend) bool {
		return send.kind == "result" && send.commandID == completed.id && send.attempt == completed.attempt
	})
	if firstFrame < 0 || result <= firstFrame {
		t.Fatal("The queued scan did not complete after a client frame on the retry.")
	}
	requireHistoryFailure(t, waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE), scan.id, failedHistoryScan, failedAt)
	stopHistoryClient(t, f, run, retry)
	requireNoHistoryRedelivery(t, firstReset, scan.id)
	requireNoHistoryRedelivery(t, retry, scan.id)
}

func requireHistoryReadyAt(t *testing.T, f *commandFixture, run string) {
	t.Helper()
	if !scalar[bool](t, f.db, `
SELECT admitted_run_id=$2 AND ready_run_id=$2 FROM link_machines WHERE machine_id=$1`, f.id, run) {
		t.Fatal("The machine did not have the named ready run.")
	}
}

func startHistoryAtEqualMark(t *testing.T, f *commandFixture, lost *lostHistoryWelcome, saved []byte, through uint64) (*runningClient, *relayLeg) {
	t.Helper()
	restoreHistory(t, f.opts, saved)
	lost.armed.Store(true)
	f.opts.Version = "0.1.0-linktest"
	f.probe.setVersion(t, "3.0.0")
	run := startClient(t, f.opts)
	leg := receive(t, f.relay.legs, "the restored equal-mark client to connect")
	number := lost.wait(t, f, leg)
	hello := leg.observe()
	if number != through || hello.hello.machineID != f.id || hello.hello.first != through+1 ||
		hello.lastEventNumber != through || hello.acknowledgedEventNumber != through ||
		mark(t, f.db, f.id) != through {
		t.Fatal("The equal-mark restore did not announce exactly the committed mark or receive it back.")
	}
	return run, leg
}

func retryHistoryAtEqualMark(t *testing.T, f *commandFixture, lost *lostHistoryWelcome, first *relayLeg, through uint64) *relayLeg {
	t.Helper()
	lost.cut(t, f, first)
	f.relay.blockNew.Store(false)
	retry := receive(t, f.relay.legs, "the restored equal-mark client to retry")
	welcome := waitForWelcome(t, retry)
	if welcome.hello != first.observe().hello || welcome.mark != through ||
		welcome.lastEventNumber != through || welcome.acknowledgedEventNumber != through {
		t.Fatal("The retried equal-mark run did not keep the same history bounds and Welcome mark.")
	}
	return retry
}
