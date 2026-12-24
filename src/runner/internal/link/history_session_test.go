package link

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sysinfo"
)

func historyNextMessage(t *testing.T, leg *wireLeg) *linkv1.OpenRequest {
	t.Helper()
	for {
		frame := leg.next(t)
		if frame.GetHeartbeat() == nil {
			return frame
		}
		leg.send(t, ackHeartbeat())
	}
}

func watchHistoryHandoffs(t *testing.T) *atomic.Int32 {
	t.Helper()
	count := new(atomic.Int32)
	useSessionIO(t, func(_ context.Context, _ *session, wire runSessionIO) runSessionIO {
		send := wire.send
		wire.send = func(frame *linkv1.OpenRequest) error {
			count.Add(1)
			return send(frame)
		}
		return wire
	})
	return count
}

func TestHistoryWelcomeAdoptsAndReports(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for _, mark := range []uint64{9, 1} {
		name := "adoption"
		if mark == 1 {
			name = "in-range prefix"
		}
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared commit setting.
			synctest.Test(t, func(t *testing.T) {
				testHistoryFirstFrame(t, mark)
			})
		})
	}
	t.Run("retires pending reports on a jump", func(t *testing.T) {
		// Serial. This case changes the shared commit setting.
		synctest.Test(t, func(t *testing.T) { testHistoryRetiresCaptures(t, nil) })
	})
	t.Run("keeps the late numbered suffix", func(t *testing.T) {
		// Serial. This case changes the shared commit setting.
		withFolderInspector(t, testHistoryRetiresCaptures)
	})
}

func testHistoryFirstFrame(t *testing.T, mark uint64) {
	t.Helper()
	f := newRunPeerFixture(t, protocols[0])
	oldInventory := &linkv1.Event{HappenedAt: runWelcome(waitingApproval, 1, 0).GetServerTime(), Report: &linkv1.Event_HarnessesFound{
		HarnessesFound: &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "codex", Version: proto.String("old-version")}}},
	}}
	f.seed(t, fixtureFactsPayload(t, "old facts"), filterFixturePayload(t, oldInventory))

	committing, committed := make(chan struct{}, 1), make(chan struct{}, 1)
	resumeCommit := make(chan struct{})
	releaseCommit := sync.OnceFunc(func() { close(resumeCommit) })
	defer releaseCommit()
	finalAck := make(chan struct{}, 1)
	lastReport := uint64(11)
	if mark == 1 {
		lastReport = 4
	}
	t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		var reconciling, acked bool
		err := db.Update(func(tx *bolt.Tx) error {
			rows := tx.Bucket(eventsBucket)
			next := historyTransactionNext(tx)
			hadPrefix, hadLast := rows.Get(be(1)) != nil, rows.Get(be(lastReport)) != nil
			if err := write(tx); err != nil {
				return err
			}
			reconciling = hadPrefix && rows.Get(be(1)) == nil
			acked = hadLast && rows.Get(be(lastReport)) == nil
			if reconciling {
				if mark > 2 && (historyTransactionNext(tx) != mark+1 || rows.Get(be(2)) != nil) ||
					mark == 1 && (historyTransactionNext(tx) != next || rows.Get(be(2)) == nil) {
					return errors.New("the reconciliation transaction wrote the wrong history")
				}
				committing <- struct{}{}
				<-resumeCommit
			}
			return nil
		})
		if err == nil && reconciling {
			committed <- struct{}{}
		}
		if err == nil && acked {
			finalAck <- struct{}{}
		}
		return err
	}))
	callback, resumeCallback := make(chan struct{}, 1), make(chan struct{})
	releaseCallback := sync.OnceFunc(func() { close(resumeCallback) })
	defer releaseCallback()
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		callback <- struct{}{}
		select {
		case <-resumeCallback:
		case <-ctx.Done():
		}
	}
	probes := runReportProbes
	captured := make(chan struct{}, 8)
	runReportProbes.readFacts = func(version string) (sysinfo.Facts, error) {
		captured <- struct{}{}
		return probes.readFacts(version)
	}
	handoffs := watchHistoryHandoffs(t)
	cancel, done := f.start(t)
	defer cancel()
	leg := f.next(t, 0)
	hello := requireHistoryHello(t, f, leg, 3, 0, 2)
	leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, mark)))
	receiveNow(t, committing, "Welcome did not reach its required history commit")
	cmd := stateCommand(1, time.Now().Add(time.Minute), 2, approvedApproval, "fixture machine")
	leg.send(t, commandFrame(cmd))
	pending := leg.read()
	requireEmpty(t, pending, "the peer received a frame while the history write was parked")
	if handoffs.Load() != 0 {
		t.Fatal("a post-Welcome frame was handed off before the history commit")
	}
	requireEmpty(t, captured, "an approved Welcome started a fresh capture during the history write")
	requireEmpty(t, callback, "the adoption callback ran before the history commit")
	releaseCommit()
	receiveNow(t, committed, "the Welcome history transaction did not commit")
	receiveNow(t, callback, "the adoption callback did not run after the durable Welcome")
	requireEmpty(t, pending, "the runner sent a frame while the adoption callback was held")
	requireEmpty(t, captured, "fresh Facts began while the adoption callback was held")
	if handoffs.Load() != 0 {
		t.Fatal("the adoption callback did not hold post-Welcome handoff")
	}
	releaseCallback()

	read := receiveNow(t, pending, "the runner remained silent after saving Welcome")
	if read.err != nil {
		t.Fatal("the runner closed the stream after saving Welcome")
	}
	var facts, inventory, result bool
	next := mark + 1
	for frame := read.frame; !facts || !inventory || !result; frame = leg.next(t) {
		switch {
		case frame.GetHeartbeat() != nil:
			leg.send(t, ackHeartbeat())
		case frame.GetCommandResult() != nil && !result:
			wantCommandResult(t, frame.GetCommandResult(), cmd, commandDone)
			result = true
		case frame.GetEvent() != nil:
			event := frame.GetEvent()
			if event.GetNumber() != next {
				t.Fatalf("the peer received report %d, want %d", event.GetNumber(), next)
			}
			switch {
			case event.GetNumber() == 2 && mark == 1:
				if !proto.Equal(event.GetHarnessesFound(), oldInventory.GetHarnessesFound()) {
					t.Fatal("the in-range mark changed the retained inventory")
				}
			case !facts && event.GetFacts().GetRunnerVersion() == f.opts.Version:
				facts = true
			case !inventory && hasFixtureInventory(event.GetHarnessesFound()):
				inventory = true
			default:
				t.Fatal("the resulting history did not contain the two current reports")
			}
			leg.send(t, ackEvent(next))
			next++
		default:
			t.Fatal("the peer received an unexpected post-Welcome frame")
		}
		if facts && inventory && result {
			break
		}
	}
	receiveNow(t, finalAck, "the final fresh report acknowledgement did not commit")
	leg.refuse <- peerError(connect.CodeUnavailable, "", "")
	leg = f.next(t, 0)
	retry := requireRevisionTwoAnnouncement(t, f, leg, 3)
	if retry.GetRunId() != hello.GetRunId() || retry.GetAcknowledgedEventNumber() != lastReport ||
		retry.GetLastEventNumber() < lastReport {
		t.Fatal("the redial did not keep the process pair and announce the adopted history")
	}
	cancel()
	f.stop(t, done, nil)
}

func TestHistoryWelcomeRetries(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for _, empty := range []bool{false, true} {
		name := "retained suffix"
		if empty {
			name = "advanced empty store"
		}
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				seedHistoryBounds(t, f)
				floor := uint64(2)
				if empty {
					s := mustOpen(t, f.opts.Folder, StoreOptions{})
					if s.Ack(4) != nil || s.Close() != nil {
						t.Fatal("could not empty the acknowledged history")
					}
					floor = 4
				}
				cancel, done := f.start(t)
				defer cancel()

				leg := f.next(t, 0)
				hello := requireHistoryHello(t, f, leg, 5, floor, 4)
				for i, mark := range []uint64{floor - 1, uint64(math.MaxInt64) + 1, math.MaxUint64} {
					started := time.Now()
					leg.send(t, welcomeFrame(runWelcome(waitingApproval, 1, mark)))
					receiveNow(t, leg.closed, "the invalid mark did not close its stream")
					requireEmpty(t, done, "an invalid Welcome stopped the runner process")
					delay := time.Second << i
					time.Sleep(delay - time.Nanosecond)
					requireEmpty(t, f.peer.opens, "an invalid Welcome skipped the failed-connect delay")
					leg = f.next(t, time.Nanosecond)
					if time.Since(started) != delay {
						t.Error("the redial did not follow the existing failed-connect delay")
					}
					retry := requireHistoryHello(t, f, leg, 5, floor, 4)
					if retry.GetRunId() != hello.GetRunId() {
						t.Fatal("an invalid Welcome changed the process identifier")
					}
				}
				leg.send(t, welcomeFrame(runWelcome(waitingApproval, 1, floor)))
				requireRevisionTwoBareHeartbeat(t, leg, 0)
				for n := floor + 1; n <= 4; n++ {
					requireRevisionTwoRetainedEvent(t, leg, n)
				}
				cancel()
				f.stop(t, done, nil)
			})
		})
	}
	t.Run("rejected Welcome leaves the outage worker running", func(t *testing.T) {
		// Serial. This case changes the shared commit setting.
		withFolderInspector(t, func(t *testing.T, calls <-chan *folderReadCall) {
			f := newFolderPeer(t, 3, 0)
			cmd := folderTestCommand(5)
			disk := observeFolderDisk(t, "", cmd)
			cancel, done := f.start(t)
			defer cancel()
			first := f.next(t, 0)
			requireHistoryHello(t, f, first, 3, 2, 2)
			first.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 2)))
			first.send(t, commandFrame(cmd))
			call := requireFolderStart(t, calls, cmd)

			first.refuse <- peerError(connect.CodeUnavailable, "", "")
			bad := f.next(t, 0)
			requireHistoryHello(t, f, bad, 3, 2, 2)
			bad.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 1)))
			receiveNow(t, bad.closed, "the stale Welcome did not close the rejected stream")
			requireEmpty(t, done, "the rejected Welcome stopped the approved outage")
			call.result <- folderReadResult{facts: folderTestFacts()}
			synctest.Wait()
			if record := disk.record(t, cmd); record.reportNumber != 3 || record.receipt.State != receiptFinished {
				t.Fatal("the outage worker did not settle the folder completion after the rejected Welcome")
			}
			good := f.next(t, time.Second)
			requireHistoryHello(t, f, good, 3, 2, 3)
			good.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 2)))
			report := eventOnLeg(t, good)
			if report.GetNumber() != 3 || report.GetFolderSeen().GetCommandId() != cmd.GetId() {
				t.Fatal("the usable Welcome did not replay the outage folder report")
			}
			cancel()
			f.stop(t, done, nil)
		})
	})
}

func TestHistoryWelcomeCoveredDamage(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, tc := range []struct {
		name       string
		damagedRow int
		mark       uint64
	}{
		{"first validation batch", 2, 9},
		{"second validation batch", 33, 43},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				payload := fixtureFactsPayload(t, "good row")
				rows := append(slices.Repeat([][]byte{payload}, tc.damagedRow-1), []byte{1, 0xff})
				f.seed(t, rows...)
				putReceipts(t, f.file(), map[string]string{
					scanCommand(1, 1, tNow).GetId(): revisionTwoReceiptJSON(tNow, receiptStarted, `,"last_event_number":null`),
				})
				before := historyFileBytes(t, f.file())
				handoffs := watchHistoryHandoffs(t)
				cancel, done := f.start(t)
				defer cancel()
				leg := f.next(t, 0)
				requireHistoryHello(t, f, leg, uint64(tc.damagedRow)+1, 0, uint64(tc.damagedRow))
				leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, tc.mark)))
				read := receiveNow(t, leg.read(), "the runner did not close the stream after detecting covered damage")
				if read.err == nil {
					t.Fatal("the peer received a post-Welcome frame before the damage stop")
				}
				requireRecoveryStop(t, f, done, false)
				stops := 0
				for _, line := range f.diagnostics(t) {
					if line.Msg == "link_stopped" {
						stops++
						const damageMessage = "Restore the original runner.db history or remove this machine and enroll again with fresh state."
						if line.Level != "ERROR" || line.Code != "store_failed" || line.Message != damageMessage {
							t.Error("the covered damage did not use the existing damage diagnostic")
						}
					}
				}
				if stops != 1 || handoffs.Load() != 0 || !bytes.Equal(before, historyFileBytes(t, f.file())) {
					t.Fatal("covered damage did not stop once before any frame or durable change")
				}
			})
		})
	}
}

func TestHistoryWelcomeRestartsAtCommit(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for _, durable := range []bool{false, true} {
		name := "abort"
		if durable {
			name = "uncertain commit"
		}
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared commit setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				seedHistoryBounds(t, f)
				// Keep the restarted stream's receipt observation clear of fresh appends.
				release := make(chan struct{})
				resume := sync.OnceFunc(func() { close(release) })
				defer resume()
				runReportProbes.readFacts = func(string) (sysinfo.Facts, error) {
					<-release
					return sysinfo.Facts{}, errReadFacts
				}
				expiry := time.Now().Add(time.Minute)
				cmd := scanCommand(1, 1, expiry)
				putReceipts(t, f.file(), map[string]string{cmd.GetId(): revisionTwoReceiptJSON(expiry, receiptStarted, `,"last_event_number":null`)})

				injected := errors.New("injected adoption commit failure")
				attempted := make(chan struct{}, 1)
				restore := swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
					reset := false
					err := db.Update(func(tx *bolt.Tx) error {
						if err := write(tx); err != nil {
							return err
						}
						reset = historyTransactionNext(tx) == 10
						if reset {
							attempted <- struct{}{}
							if !durable {
								return injected
							}
						}
						return nil
					})
					if reset && err == nil {
						return injected
					}
					return err
				})
				defer restore()
				stop, done := f.start(t)
				defer stop()
				first := f.next(t, 0)
				hello := requireHistoryHello(t, f, first, 5, 2, 4)
				first.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 9)))
				receiveNow(t, attempted, "Welcome did not try to advance the saved counter")
				f.stop(t, done, ErrStoreFailed)

				cancel, restarted := f.start(t)
				defer cancel()
				leg := f.next(t, 0)
				firstEvent, ack, last := uint64(5), uint64(2), uint64(4)
				if durable {
					firstEvent, ack, last = 10, 9, 9
				}
				retry := requireHistoryHello(t, f, leg, firstEvent, ack, last)
				if retry.GetRunId() == hello.GetRunId() {
					t.Fatal("a restart after adoption failure reused the earlier run identifier")
				}
				if durable {
					leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 9)))
					repeat := attemptCommand(cmd, 2)
					leg.send(t, commandFrame(repeat))
					result := resultOnReceiptLeg(t, leg)
					wantCommandResult(t, result, repeat, outcomeInterrupted)
					if result.GetLastEventNumber() != 4 {
						t.Fatal("the restarted runner did not replay the inherited receipt at the original process boundary")
					}
				}
				cancel()
				resume()
				f.stop(t, restarted, nil)
			})
		})
	}
}

func TestHistoryLiveAckRetries(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	synctest.Test(t, func(t *testing.T) {
		f := newRunPeerFixture(t, protocols[0])
		payload := fixtureFactsPayload(t, "retained")
		f.seed(t, payload, payload)
		var writes atomic.Int32
		t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
			writes.Add(1)
			return db.Update(write)
		}))
		var stream int
		useSessionIO(t, func(ctx context.Context, _ *session, wire runSessionIO) runSessionIO {
			stream++
			if stream == 1 {
				send := wire.send
				wire.send = func(frame *linkv1.OpenRequest) error {
					err := send(frame)
					if err == nil && frame.GetEvent().GetNumber() == 1 {
						<-ctx.Done()
						return ctx.Err()
					}
					return err
				}
			}
			return wire
		})
		cancel, done := f.start(t)
		defer cancel()
		first := f.next(t, 0)
		hello := requireHistoryHello(t, f, first, 3, 0, 2)
		first.send(t, welcomeFrame(runWelcome(waitingApproval, 1, 0)))
		requireRevisionTwoBareHeartbeat(t, first, 0)
		requireRevisionTwoRetainedEvent(t, first, 1)
		first.send(t, ackEvent(2))
		receiveNow(t, first.closed, "an acknowledgement of an unhanded event did not close the stream")
		if writes.Load() != 0 {
			t.Fatal("the premature acknowledgement opened a history write")
		}
		requireEmpty(t, done, "the premature acknowledgement stopped the runner process")
		second := f.next(t, 0)
		retry := requireHistoryHello(t, f, second, 3, 0, 2)
		if retry.GetRunId() != hello.GetRunId() {
			t.Fatal("an invalid live acknowledgement changed the process identifier")
		}
		second.send(t, welcomeFrame(runWelcome(waitingApproval, 1, 0)))
		requireRevisionTwoBareHeartbeat(t, second, 0)
		for n := uint64(1); n <= 2; n++ {
			requireRevisionTwoRetainedEvent(t, second, n)
		}
		seen := false
		for _, line := range f.diagnostics(t) {
			seen = seen || line.Msg == "link_disconnected" && line.Code == "invalid_frame"
			if line.Msg == "link_stopped" {
				t.Fatal("the live acknowledgement produced a terminal diagnostic")
			}
		}
		if !seen {
			t.Fatal("the invalid live acknowledgement did not report a protocol disconnect")
		}
		cancel()
		f.stop(t, done, nil)
	})
}

func TestHistoryWelcomeSequenceCeiling(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, mark := range []uint64{math.MaxInt64 - 1, math.MaxInt64} {
		t.Run(fmt.Sprint(mark), func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				f.seed(t)
				var reports atomic.Int32
				useSessionIO(t, func(_ context.Context, _ *session, wire runSessionIO) runSessionIO {
					send := wire.send
					wire.send = func(frame *linkv1.OpenRequest) error {
						if frame.GetEvent() != nil {
							reports.Add(1)
						}
						return send(frame)
					}
					return wire
				})
				cancel, done := f.start(t)
				defer cancel()
				leg := f.next(t, 0)
				requireHistoryHello(t, f, leg, 1, 0, 0)
				leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, mark)))
				if mark < math.MaxInt64 {
					event := eventOnLeg(t, leg)
					if event.GetNumber() != math.MaxInt64 || event.GetFacts().GetRunnerVersion() != f.opts.Version {
						t.Fatal("the one remaining report did not use the last legal number")
					}
					leg.send(t, ackEvent(math.MaxInt64))
				}
				f.stop(t, done, nil)
				if reports.Load() != int32(math.MaxInt64-mark) {
					t.Fatal("exhaustion handed off the wrong number of reports")
				}
				stops := 0
				for _, line := range f.diagnostics(t) {
					if line.Msg == "link_stopped" && line.Code == "sequence_exhausted" {
						stops++
					}
				}
				if stops != 1 {
					t.Fatal("the exhausted process did not retain the sequence exhaustion diagnostic")
				}
				store := mustOpen(t, f.opts.Folder, StoreOptions{})
				if store.Next() != uint64(math.MaxInt64)+1 || store.Len() != 0 {
					t.Fatal("the saved exhausted history wrapped or retained an unexpected report")
				}
			})
		})
	}
}

func testHistoryRetiresCaptures(t *testing.T, folderCalls <-chan *folderReadCall) {
	t.Helper()
	lateSuffix := folderCalls != nil
	defaults, err := withStoreDefaults(StoreOptions{})
	if err != nil {
		t.Fatal("could not inspect the default outbox limit")
	}
	var f *runPeerFixture
	if lateSuffix {
		// Let one outage report tick occur between Hello and Welcome.
		oldTimeout := handshakeTimeout
		handshakeTimeout = reportInterval + time.Second
		t.Cleanup(func() { handshakeTimeout = oldTimeout })
		f = newRunPeerFixture(t, protocols[0])
		f.opts.ScanOptions.Home = "/work/home"
		f.seed(t)
	} else {
		// The initial approved capture leaves both unnumbered report slots pending.
		f = newFolderPeer(t, 1, defaults.MaxEvents)
	}

	probes := fixtureReportProbes()
	fresh, releaseFacts := make(chan struct{}, 1), make(chan struct{})
	resumeFacts := sync.OnceFunc(func() { close(releaseFacts) })
	defer resumeFacts()
	scanStarted, oldCanceled, releaseOld := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resumeOld := sync.OnceFunc(func() { close(releaseOld) })
	defer resumeOld()
	var afterHello atomic.Bool
	runReportProbes.readFacts = func(string) (sysinfo.Facts, error) {
		if afterHello.Load() {
			fresh <- struct{}{}
			<-releaseFacts
			return probes.readFacts("current facts")
		}
		return probes.readFacts("before reconciliation")
	}
	inventory := func(version string) []harness.Found {
		return []harness.Found{{Harness: harness.Definitions()[0].Name, Version: version, Installed: true}}
	}
	var scans atomic.Int32
	runReportProbes.scan = func(ctx context.Context, _ harness.ScanOptions) []harness.Found {
		switch scans.Add(1) {
		case 1:
			return inventory("old pending")
		case 2:
			close(scanStarted)
			select {
			case <-ctx.Done():
				close(oldCanceled)
			case <-releaseOld:
				return inventory("retired capture")
			}
			<-releaseOld
			return inventory("retired capture")
		case 3:
			return inventory("fresh inventory")
		default:
			return inventory("new requested scan")
		}
	}
	var folder *linkv1.Command
	folderAppended := make(chan uint64, 1)
	suffixPayload := make(chan []byte, 1)
	var lateNumber atomic.Uint64
	if lateSuffix {
		t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
			var payload []byte
			err := db.Update(func(tx *bolt.Tx) error {
				rows := tx.Bucket(eventsBucket)
				key := be(lateNumber.Load())
				missing := rows.Get(key) == nil
				if err := write(tx); err != nil {
					return err
				}
				if missing {
					payload = bytes.Clone(rows.Get(key))
				}
				return nil
			})
			if err == nil && payload != nil {
				suffixPayload <- payload
			}
			return err
		}))
		folder = folderTestCommand(5)
		f.opts.AfterFolderReport = func(_ context.Context, n uint64) error {
			folderAppended <- n
			return nil
		}
	}
	cancel, done := f.start(t)
	defer cancel()
	first := f.next(t, 0)
	hello := first.hello(t)
	f.peer.prove(t, first, hello)
	first.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	if lateSuffix {
		for n := uint64(1); n <= 2; n++ {
			if eventOnLeg(t, first).GetNumber() != n {
				t.Fatal("the startup did not send both reports before the outage")
			}
			first.send(t, ackEvent(n))
		}
	}
	synctest.Wait()
	if scans.Load() != 1 {
		t.Fatal("the first Welcome did not finish its automatic inventory probe")
	}
	expiry := time.Now().Add(time.Minute)
	old := scanCommand(6, 1, expiry)
	first.send(t, commandFrame(old))
	receiveNow(t, scanStarted, "the old requested scan did not park")
	var call *folderReadCall
	if lateSuffix {
		first.send(t, commandFrame(folder))
		call = requireFolderStart(t, folderCalls, folder)
	}

	first.refuse <- peerError(connect.CodeUnavailable, "", "")
	leg := f.next(t, 0)
	retry := leg.hello(t)
	f.peer.prove(t, leg, retry)
	if retry.GetRunId() != hello.GetRunId() || retry.GetFirstEventNumber() != hello.GetFirstEventNumber() {
		t.Fatal("the second Welcome did not use the original process announcement")
	}
	mark := retry.GetLastEventNumber() + 8
	if !lateSuffix && retry.GetLastEventNumber() != uint64(defaults.MaxEvents) {
		t.Fatal("the jump fixture did not hold a full outbox")
	}
	var oldSuffix *linkv1.Event
	if lateSuffix {
		if retry.GetAcknowledgedEventNumber() != 2 || retry.GetLastEventNumber() != 3 {
			t.Fatal("the second Hello did not announce the first outage report")
		}
		mark = retry.GetLastEventNumber() + 1
		lateNumber.Store(mark + 1)
		call.result <- folderReadResult{facts: folderTestFacts()}
		if n := receiveNow(t, folderAppended, "the first late write did not commit"); n != mark {
			t.Fatal("the first late write did not receive the Welcome number")
		}
		time.Sleep(reportInterval)
		payload := receiveNow(t, suffixPayload, "the second late write did not commit")
		var err error
		oldSuffix, err = decodeNumberedReport(mark+1, payload)
		if err != nil || oldSuffix.GetFacts().GetRunnerVersion() != "before reconciliation" {
			t.Fatal("the late numbered suffix was not the expected outage Facts")
		}
	}
	afterHello.Store(true)
	leg.send(t, welcomeFrame(runWelcome(approvedApproval, 2, mark)))
	receiveNow(t, oldCanceled, "reconciliation did not cancel the old requested scan")
	resumeOld()
	receiveNow(t, fresh, "the reconciled stream did not start a new Facts capture")

	next := mark + 1
	if lateSuffix {
		event := eventOnLeg(t, leg)
		if !proto.Equal(event, oldSuffix) {
			t.Fatal("the already-numbered late suffix changed its original number or payload")
		}
		leg.send(t, ackEvent(next))
		next++
	}
	resumeFacts()
	if event := eventOnLeg(t, leg); event.GetNumber() != next || event.GetFacts().GetRunnerVersion() != "current facts" {
		t.Fatal("a pending Facts capture was published ahead of the current Facts")
	}
	leg.send(t, ackEvent(next))
	next++
	requireHistoryInventory(t, eventOnLeg(t, leg), next, "fresh inventory")
	leg.send(t, ackEvent(next))
	next++

	newScan := scanCommand(7, 1, expiry)
	leg.send(t, commandFrame(newScan))
	var eventSeen, resultSeen bool
	for !eventSeen || !resultSeen {
		frame := historyNextMessage(t, leg)
		switch {
		case frame.GetEvent() != nil && !eventSeen:
			requireHistoryInventory(t, frame.GetEvent(), next, "new requested scan")
			eventSeen = true
		case frame.GetCommandResult() != nil && !resultSeen:
			wantCommandResult(t, frame.GetCommandResult(), newScan, commandDone)
			resultSeen = true
		default:
			t.Fatal("the reconciled stream sent work from a retired capture")
		}
	}
	if scans.Load() != 4 {
		t.Fatal("the retired scan slot did not allow exactly one new requested scan")
	}
	pending := leg.read()
	requireEmpty(t, pending, "the retired scan or a pending report handed off extra work")
	cancel()
	f.stop(t, done, nil)
}

func requireHistoryInventory(t *testing.T, event *linkv1.Event, number uint64, version string) {
	t.Helper()
	if event.GetNumber() == number {
		for _, row := range event.GetHarnessesFound().GetHarnesses() {
			if row.GetName() == string(harness.Definitions()[0].Name) && row.GetVersion() == version {
				return
			}
		}
	}
	t.Fatalf("the peer did not receive the expected inventory at event %d", number)
}

func TestHistoryWelcomePreservesReceipts(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	t.Run("replays inherited and terminal receipts", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) {
			f := newRunPeerFixture(t, protocols[0])
			payload := fixtureFactsPayload(t, "old")
			f.seed(t, payload, payload, payload)
			expiry := time.Now().Add(time.Minute)
			scan := scanCommand(1, 4, expiry)
			state := attemptCommand(stateCommand(2, expiry, 2, approvedApproval, "fixture machine"), 3)
			inherited := scanCommand(3, 2, expiry)
			saved := map[string]string{
				scan.GetId():      revisionTwoReceiptJSON(expiry, receiptFinished, `,"last_event_number":2,"result":"AQ=="`),
				state.GetId():     revisionTwoReceiptJSON(expiry, receiptFinished, `,"last_event_number":3,"result":"AQ=="`),
				inherited.GetId(): revisionTwoReceiptJSON(expiry, receiptStarted, `,"last_event_number":null`),
			}
			saved[state.GetId()] = strings.Replace(saved[state.GetId()], `"standing":false`, `"standing":true`, 1)
			putReceipts(t, f.file(), saved)
			// Block the Welcome worker before either automatic report can append.
			release := make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			runReportProbes.readFacts = func(string) (sysinfo.Facts, error) {
				<-release
				return sysinfo.Facts{}, errReadFacts
			}
			var scans atomic.Int32
			runReportProbes.scan = func(context.Context, harness.ScanOptions) []harness.Found {
				scans.Add(1)
				return nil
			}
			cancel, done := f.start(t)
			defer cancel()
			leg := f.next(t, 0)
			requireHistoryHello(t, f, leg, 4, 0, 3)
			leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 9)))
			for _, want := range []struct {
				command *linkv1.Command
				outcome linkv1.CommandOutcome
				number  uint64
			}{
				{scan, commandDone, 2}, {state, commandDone, 3}, {inherited, outcomeInterrupted, 3},
			} {
				leg.send(t, commandFrame(want.command))
				result := resultOnReceiptLeg(t, leg)
				wantCommandResult(t, result, want.command, want.outcome)
				if result.GetLastEventNumber() != want.number {
					t.Errorf("a retried command did not keep saved number %d", want.number)
				}
			}
			if scans.Load() != 0 {
				t.Fatal("a retried scan started the probe a second time")
			}
			cancel()
			resume()
			f.stop(t, done, nil)
			after := readReceipts(t, f.file())
			if after[scan.GetId()] != saved[scan.GetId()] || after[state.GetId()] != saved[state.GetId()] {
				t.Fatal("adoption or repeat changed a terminal receipt's bytes")
			}
		})
	})

	t.Run("fresh SetState finishes at the adopted mark", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) {
			f := newRunPeerFixture(t, protocols[0])
			f.seed(t, fixtureFactsPayload(t, "old"))
			release := make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			runReportProbes.readFacts = func(string) (sysinfo.Facts, error) {
				<-release
				return sysinfo.Facts{}, errReadFacts
			}
			cancel, done := f.start(t)
			defer cancel()
			leg := f.next(t, 0)
			requireHistoryHello(t, f, leg, 2, 0, 1)
			leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, 9)))
			cmd := stateCommand(5, time.Now().Add(time.Minute), 2, approvedApproval, "fixture machine")
			leg.send(t, commandFrame(cmd))
			result := resultOnReceiptLeg(t, leg)
			wantCommandResult(t, result, cmd, commandDone)
			if result.GetLastEventNumber() != 9 {
				t.Fatal("a fresh SetState did not send the durable last number before fresh reports")
			}
			cancel()
			resume()
			f.stop(t, done, nil)
			r, _, ok := readReceipt([]byte(readReceipts(t, f.file())[cmd.GetId()]), 64)
			if !ok || r.State != receiptFinished || !r.Standing || r.watermark() != 9 {
				t.Fatal("a fresh SetState did not save the adopted mark in its standing receipt")
			}
		})
	})

	for _, mark := range []uint64{0, 9} {
		t.Run(fmt.Sprintf("fresh scan barrier at Welcome %d", mark), func(t *testing.T) {
			// Serial. This case changes the shared commit setting.
			withFolderInspector(t, func(t *testing.T, calls <-chan *folderReadCall) {
				testHistoryScanBarrier(t, calls, mark)
			})
		})
	}
}

func testHistoryScanBarrier(t *testing.T, calls <-chan *folderReadCall, mark uint64) {
	t.Helper()
	f := newRunPeerFixture(t, protocols[0])
	f.opts.ScanOptions.Home = "/work/home"
	f.seed(t)
	expiry := time.Now().Add(time.Minute)
	scan := scanCommand(2, 1, expiry)
	park := stateCommand(3, expiry, 2, approvedApproval, "fixture machine")
	folder := folderTestCommand(4)
	parked, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	type receiptBarrier struct {
		number, durable uint64
		inventory       bool
	}
	finished := make(chan receiptBarrier, 1)
	folderNumber := make(chan uint64, 1)
	f.opts.AfterFolderReport = func(_ context.Context, n uint64) error {
		folderNumber <- n
		return nil
	}
	var latest atomic.Uint64
	var observed bool
	t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		var last uint64
		var barrier *receiptBarrier
		err := db.Update(func(tx *bolt.Tx) error {
			if err := write(tx); err != nil {
				return err
			}
			last = historyTransactionNext(tx) - 1
			r, _, ok := readReceipt(tx.Bucket(receiptsBucket).Get([]byte(scan.GetId())), 64)
			if !observed && ok && r.State == receiptFinished {
				event, err := decodeNumberedReport(last, tx.Bucket(eventsBucket).Get(be(last)))
				barrier = &receiptBarrier{r.watermark(), last, err == nil && hasFixtureInventory(event.GetHarnessesFound())}
			}
			return nil
		})
		if err == nil {
			latest.Store(last)
			if barrier != nil {
				observed = true
				finished <- *barrier
			}
		}
		return err
	}))
	handoff := make(chan uint64, 1)
	useSessionIO(t, func(ctx context.Context, _ *session, wire runSessionIO) runSessionIO {
		send := wire.send
		wire.send = func(frame *linkv1.OpenRequest) error {
			switch frame.GetCommandResult().GetCommandId() {
			case park.GetId():
				close(parked)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			case scan.GetId():
				handoff <- latest.Load()
			}
			return send(frame)
		}
		return wire
	})
	cancel, done := f.start(t)
	defer cancel()
	leg := f.next(t, 0)
	requireHistoryHello(t, f, leg, 1, 0, 0)
	leg.send(t, welcomeFrame(runWelcome(approvedApproval, 1, mark)))
	for n := mark + 1; n <= mark+2; n++ {
		if eventOnLeg(t, leg).GetNumber() != n {
			t.Fatal("the Welcome did not append both automatic reports before the scan")
		}
		leg.send(t, ackEvent(n))
	}
	leg.send(t, commandFrame(park))
	receiveNow(t, parked, "the sender did not park before handing off the fresh results")
	leg.send(t, commandFrame(folder))
	call := requireFolderStart(t, calls, folder)
	leg.send(t, commandFrame(scan))
	barrier := receiveNow(t, finished, "the scan did not commit its receipt with the sender parked")
	if barrier.number != mark+3 || barrier.number != barrier.durable || !barrier.inventory {
		t.Fatal("the fresh scan receipt did not name the durable last event, including its own inventory")
	}
	call.result <- folderReadResult{facts: folderTestFacts()}
	later := receiveNow(t, folderNumber, "the separate report did not append before the scan result handoff")
	if later <= barrier.number {
		t.Fatal("the separate report did not advance durable history past the scan receipt")
	}
	resume()
	var result *linkv1.CommandResult
	for result == nil {
		frame := historyNextMessage(t, leg)
		if candidate := frame.GetCommandResult(); candidate.GetCommandId() == scan.GetId() {
			result = candidate
		}
	}
	wantCommandResult(t, result, scan, commandDone)
	atHandoff := receiveNow(t, handoff, "the scan result did not hand off")
	if result.GetLastEventNumber() != barrier.number || atHandoff < later || result.GetLastEventNumber() >= atHandoff {
		t.Fatal("the scan result did not keep the exact finish number after a separate report committed")
	}
	cancel()
	f.stop(t, done, nil)
}
