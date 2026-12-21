package linktest

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"

	"github.com/qnlbnsl/lgtm-studio/src/client/clienttest"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestSprintFourCorruptRequiredHistoryStops(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := servertest.Start(t, servertest.Options{Password: fixturePassword})
	r := startRelay(t, server.Link())
	logs := new(diagnostics)
	opts := newClient(t, logs)
	id := join(t, server.Clients(t), opts, r.address)
	db := openObserver(t, server)
	filename := filepath.Join(opts.StateDir, "client.db")
	seedPairedEvents(t, opts, []byte{1, 0xff})
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal("Could not read the seeded client history before starting the client.")
	}

	startClient(t, opts).expectCleanExit(t)
	requireSingleHistoryStop(t, logs, "store_failed")
	leg := receive(t, r.legs, "the admitted stream before the local stop")
	receive(t, leg.requestsDone, "the stopped client's last request")
	trace := leg.observe()
	after, err := os.ReadFile(filename)
	if !trace.welcomed || len(trace.events) != 0 || len(trace.results) != 0 || len(r.legs) != 0 ||
		err != nil || !bytes.Equal(after, before) || mark(t, db, id) != 0 {
		t.Fatal("The local history stop changed retained state, replayed traffic or retried the connection.")
	}
}

func pairedMachineWatch(t *testing.T, page lgtmv1connect.ClientServiceClient) *connect.ServerStreamForClient[webv1.WatchClientsResponse] {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	watch, err := page.WatchClients(ctx, connect.NewRequest(&webv1.WatchClientsRequest{}))
	if err != nil {
		t.Fatal("The paired machine watch did not open.")
	}
	t.Cleanup(func() { _ = watch.Close() })
	return watch
}

func requireSingleHistoryStop(t *testing.T, logs *diagnostics, code string) {
	t.Helper()
	logs.mu.Lock()
	defer logs.mu.Unlock()
	var count int
	for _, entry := range logs.entries {
		if entry.Message == "link_stopped" && entry.Code == code {
			if !strings.Contains(entry.Remedy, "Restore the original client.db history") {
				t.Fatal("The client did not tell the owner how to recover the stopped history.")
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("The client emitted %d history remedies, want one.", count)
	}
}

func TestServerAuthorityOnHistory(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	t.Run("H1", parallel(testHistoryOlderFile))
	t.Run("H2", parallel(testHistoryMissingFile))
	t.Run("H6", parallel(testHistoryRetainedReplay))
	t.Run("H7", parallel(testHistoryRaisedMark))
}

func testHistoryOlderFile(t *testing.T) {
	var holdFrom atomic.Uint64
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	defer release()
	f := newCommandFixture(t, relayControls{holdEvent: func(number uint64) <-chan struct{} {
		if first := holdFrom.Load(); first != 0 && number >= first {
			return held
		}
		return nil
	}})
	run, leg := f.startApproved(t, 0)
	baseline := drainPairedInventory(t, f, leg, "1.0.0")
	holdFrom.Store(baseline + 1)
	f.probe.setVersion(t, "2.0.0")
	requestScan(t, f)
	scan := waitForCommand(t, leg, scanAction, 0)
	result := waitForResult(t, leg, scan, commandDone)
	if result.lastEventNumber != baseline+1 {
		t.Fatal("The real scan did not produce the retained report above the baseline.")
	}
	stopHistoryClient(t, f, run, leg)
	saved := saveHistory(t, f.opts)
	next, retained, acknowledged := readClosedHistory(t, f.opts)
	if next != baseline+2 || acknowledged != baseline || !slices.Equal(retained, []uint64{baseline + 1}) {
		t.Fatal("The saved file did not retain exactly the real scan report.")
	}
	holdFrom.Store(0)
	release()
	run = startClient(t, f.opts)
	leg = receive(t, f.relay.legs, "the original history to resume")
	current := waitForFreshHistoryReports(t, f, leg, next, "2.0.0")
	stopHistoryClient(t, f, run, leg)
	if mark(t, f.db, f.id) != current {
		t.Fatal("The original history continued to advance after its fresh reports.")
	}
	requireAcknowledgedOutbox(t, f.opts, current)

	restoreHistory(t, f.opts, saved)
	adopted := make(chan struct{}, 1)
	checkpoint := f.opts
	checkpoint.AfterHistoryAdoption = func(ctx context.Context) {
		select {
		case adopted <- struct{}{}:
		case <-ctx.Done():
		}
		<-ctx.Done()
	}
	run = startClient(t, checkpoint)
	leg = receive(t, f.relay.legs, "the restored history to connect")
	receive(t, adopted, "the saved history adoption before any new report")
	welcome := waitForWelcome(t, leg)
	if welcome.hello.machineID != f.id || welcome.mark != current || welcome.lastEventNumber != next-1 ||
		mark(t, f.db, f.id) != current || len(welcome.events) != 0 {
		t.Fatal("The older file changed the committed mark or sent an event before adoption.")
	}
	stopHistoryClient(t, f, run, leg)
	adoptedNext, suffix, floor := readClosedHistory(t, f.opts)
	if adoptedNext != current+1 || floor != current || len(suffix) != 0 {
		t.Fatal("The stopped history did not durably adopt the mark before its first append.")
	}

	restoreHistory(t, f.opts, saved)
	f.opts.Version = "0.1.0-linktest"
	f.probe.setVersion(t, "3.0.0")
	run = startClient(t, f.opts)
	leg = receive(t, f.relay.legs, "the restored history to resume without a hold")
	if waitForWelcome(t, leg).mark != current {
		t.Fatal("The second restore did not preserve the server's mark.")
	}
	through := waitForFreshHistoryReports(t, f, leg, current+1, "3.0.0")
	stopHistoryClient(t, f, run, leg)
	requireAcknowledgedOutbox(t, f.opts, through)
	if slices.ContainsFunc(leg.observe().events, func(number uint64) bool { return number <= current }) {
		t.Fatal("The restored client replayed a number already held by the server.")
	}
}

func testHistoryMissingFile(t *testing.T) {
	f := newCommandFixture(t, relayControls{})
	run, leg := f.startApproved(t, 0)
	baseline := drainPairedInventory(t, f, leg, "1.0.0")
	stopHistoryClient(t, f, run, leg)
	requireAcknowledgedOutbox(t, f.opts, baseline)
	if baseline == 0 {
		t.Fatal("The enrolled fixture did not commit its initial reports.")
	}
	identity := readHistoryFixtureFile(t, f.opts, "identity.json")
	key := readHistoryFixtureFile(t, f.opts, "machine.key")
	if os.Remove(filepath.Join(f.opts.StateDir, "client.db")) != nil {
		t.Fatal("Could not remove the stopped client's history file.")
	}
	f.probe.setVersion(t, "2.0.0")
	run = startClient(t, f.opts)
	leg = receive(t, f.relay.legs, "the client without a history file to connect")
	welcome := waitForWelcome(t, leg)
	if welcome.hello.machineID != f.id || welcome.hello.first != 1 || welcome.mark != baseline ||
		welcome.acknowledgedEventNumber != 0 || welcome.lastEventNumber != 0 {
		t.Fatal("The empty history did not authenticate as the original machine and receive its mark.")
	}
	through := waitForFreshHistoryReports(t, f, leg, baseline+1, "2.0.0")
	stopHistoryClient(t, f, run, leg)
	requireAcknowledgedOutbox(t, f.opts, through)
	if leg.observe().events[0] != baseline+1 {
		t.Fatal("The client with a new history file sent a number already held by the server.")
	}
	if !bytes.Equal(identity, readHistoryFixtureFile(t, f.opts, "identity.json")) ||
		!bytes.Equal(key, readHistoryFixtureFile(t, f.opts, "machine.key")) || len(f.relay.joins) != 1 {
		t.Fatal("Recovering the missing history changed an enrollment file or enrolled again.")
	}
}

func testHistoryRetainedReplay(t *testing.T) {
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	defer release()
	f := newCommandFixture(t, relayControls{holdEvent: func(number uint64) <-chan struct{} {
		if number >= 14 {
			return held
		}
		return nil
	}})
	approve(t, f.page, f.id, "Retained history fixture")
	withClosedClientDB(t, f.opts, true, func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			for _, number := range []uint64{11, 12, 13} {
				payload := retainedPairedEvent(t, pairedFacts(0, "retained facts"))
				if err := tx.Bucket([]byte("events")).Put(binary.BigEndian.AppendUint64(nil, number), payload); err != nil {
					return err
				}
			}
			return tx.Bucket([]byte("meta")).Put([]byte("next"), binary.BigEndian.AppendUint64(nil, 14))
		})
	})
	next, retained, acknowledged := readClosedHistory(t, f.opts)
	if next != 14 || acknowledged != 10 || !slices.Equal(retained, []uint64{11, 12, 13}) {
		t.Fatal("The replay fixture did not contain the expected retained range.")
	}
	execute(t, f.db, "INSERT INTO link_machines (machine_id, event_mark) VALUES ($1,13)", f.id)
	execute(t, f.db, "UPDATE link_machines SET event_mark=11 WHERE machine_id=$1", f.id)
	installAudit(t, f.db, f.id, 14)

	run := startClient(t, f.opts)
	leg := receive(t, f.relay.legs, "the client with a retained suffix to connect")
	welcome := waitForWelcome(t, leg)
	if welcome.mark != 11 || welcome.acknowledgedEventNumber != 10 || welcome.lastEventNumber != 13 {
		t.Fatal("The Welcome did not resume inside the retained history announced by the client.")
	}
	waitForAck(t, leg, 13)
	waitForClientToProcessReplies(t, leg)
	var events []uint64
	for _, send := range leg.observe().sends {
		if send.kind == "event" {
			events = append(events, send.number)
		}
	}
	if !slices.Equal(events, []uint64{12, 13}) || mark(t, f.db, f.id) != 13 {
		t.Fatal("The server did not receive and acknowledge exactly the missing retained suffix.")
	}
	checkAudit(t, f.db, 11, 13)
	release()
	through := waitForFreshHistoryReports(t, f, leg, 14, "1.0.0")
	stopHistoryClient(t, f, run, leg)
	requireAcknowledgedOutbox(t, f.opts, through)
}

func testHistoryRaisedMark(t *testing.T) {
	var holdFrom atomic.Uint64
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	defer release()
	f := newCommandFixture(t, relayControls{holdEvent: func(number uint64) <-chan struct{} {
		if first := holdFrom.Load(); first != 0 && number >= first {
			return held
		}
		return nil
	}})
	run, leg := f.startApproved(t, 0)
	baseline := drainPairedInventory(t, f, leg, "1.0.0")
	stopHistoryClient(t, f, run, leg)
	requireAcknowledgedOutbox(t, f.opts, baseline)
	if baseline == 0 {
		t.Fatal("The server rollback needs a nonzero acknowledged mark.")
	}
	execute(t, f.db, "UPDATE link_machines SET event_mark=$2 WHERE machine_id=$1", f.id, baseline-1)
	if mark(t, f.db, f.id) != baseline-1 {
		t.Fatal("The fixture did not roll back the disconnected machine's mark.")
	}
	holdFrom.Store(baseline + 1)
	f.opts.Version = "0.2.0-linktest"
	f.probe.setVersion(t, "2.0.0")
	run = startClient(t, f.opts)
	leg = receive(t, f.relay.legs, "the client to connect to the restored server")
	welcome := waitForWelcome(t, leg)
	if welcome.hello.machineID != f.id || welcome.acknowledgedEventNumber != baseline ||
		welcome.mark != baseline || mark(t, f.db, f.id) != baseline ||
		slices.ContainsFunc(leg.observe().sends, func(send frameSend) bool { return send.kind == "event" }) {
		t.Fatal("Admission did not commit the client's acknowledged number before any report reached the server.")
	}
	release()
	through := waitForFreshHistoryReports(t, f, leg, baseline+1, "2.0.0")
	stopHistoryClient(t, f, run, leg)
	requireAcknowledgedOutbox(t, f.opts, through)
	if leg.observe().events[0] != baseline+1 {
		t.Fatal("The server rollback replayed an event below the acknowledged floor.")
	}
}

func saveHistory(t *testing.T, opts clienttest.Options) []byte {
	t.Helper()
	return readHistoryFixtureFile(t, opts, "client.db")
}

func restoreHistory(t *testing.T, opts clienttest.Options, body []byte) {
	t.Helper()
	if os.WriteFile(filepath.Join(opts.StateDir, "client.db"), body, 0o600) != nil {
		t.Fatal("Could not restore the stopped client's history file.")
	}
}

func readHistoryFixtureFile(t *testing.T, opts clienttest.Options, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(opts.StateDir, name))
	if err != nil {
		t.Fatal("Could not read a file of the stopped client.")
	}
	return body
}

func readClosedHistory(t *testing.T, opts clienttest.Options) (next uint64, retained []uint64, acknowledged uint64) {
	t.Helper()
	withClosedClientDB(t, opts, false, func(db *bolt.DB) error {
		return db.View(func(tx *bolt.Tx) error {
			meta, events := tx.Bucket([]byte("meta")), tx.Bucket([]byte("events"))
			if meta == nil || events == nil || len(meta.Get([]byte("next"))) != 8 {
				return errors.New("the history does not hold a numbered outbox")
			}
			next = binary.BigEndian.Uint64(meta.Get([]byte("next")))
			acknowledged = next - 1
			return events.ForEach(func(key, _ []byte) error {
				if len(key) != 8 {
					return errors.New("the outbox key is invalid")
				}
				number := binary.BigEndian.Uint64(key)
				if len(retained) == 0 {
					acknowledged = number - 1
				}
				retained = append(retained, number)
				return nil
			})
		})
	})
	return next, retained, acknowledged
}

func stopHistoryClient(t *testing.T, f *commandFixture, run *runningClient, leg *relayLeg) {
	t.Helper()
	run.stop(t)
	joinHistoryLeg(t, leg)
	waitHistoryDisconnect(t, f)
}

func joinHistoryLeg(t *testing.T, leg *relayLeg) {
	t.Helper()
	receive(t, leg.done, "the history stream to close")
	receive(t, leg.requestsDone, "the history stream's request forwarding to stop")
}

func waitHistoryDisconnect(t *testing.T, f *commandFixture) {
	t.Helper()
	waitFor(t, 10*time.Second, "disconnection of the fixture machine", func() bool {
		return scalar[bool](t, f.db, "SELECT NOT EXISTS (SELECT FROM link_connections WHERE machine_id=$1)", f.id)
	})
}

func waitForFreshHistoryReports(t *testing.T, f *commandFixture, leg *relayLeg, first uint64, version string) uint64 {
	t.Helper()
	var firstFresh, facts, harnesses, inventory uint64
	waitFor(t, 10*time.Second, "the three fresh report kinds on the recovered stream", func() bool {
		trace := leg.observe()
		for i, report := range trace.reports {
			if trace.events[i] < first {
				continue
			}
			if firstFresh == 0 {
				firstFresh = trace.events[i]
			}
			if report.facts && facts == 0 {
				facts = trace.events[i]
			}
			if report.harnesses && harnesses == 0 {
				harnesses = trace.events[i]
			}
		}
		for _, report := range leg.observeSprintFive().reports {
			if report.kind == "agent_starts" && report.stage == "received" && report.number >= first && inventory == 0 {
				inventory = report.number
			}
		}
		return facts != 0 && harnesses != 0 && inventory != 0
	})
	if firstFresh != first {
		t.Fatalf("The recovered stream did not start with report %d.", first)
	}
	if !(facts < harnesses && harnesses < inventory) {
		t.Fatalf("The recovered stream sent Facts %d, HarnessesFound %d and AgentStarts %d out of order.", facts, harnesses, inventory)
	}
	waitForAck(t, leg, facts)
	waitForAck(t, leg, harnesses)
	waitForAck(t, leg, inventory)
	// The fixture's version probe reports Claude Code, so the server sends
	// DescribeHarness after the scan, and its report follows the inventory.
	described := waitForDescribeAnswer(t, f, leg)
	waitForClientToProcessReplies(t, leg)
	waitForInventory(t, f, version)
	current := max(inventory, described)
	row := waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	if row.GetVersion() != f.opts.Version || mark(t, f.db, f.id) < current {
		t.Fatal("The original machine did not become Online with the acknowledged current reports.")
	}
	return current
}
