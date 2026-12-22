package link

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func historyLogger() (*slog.Logger, *handshakeLog) {
	log := new(handshakeLog)
	return slog.New(slog.NewTextHandler(log, nil)), log
}

func historyMarked(t *testing.T, f *presenceFixture, row claimFixtureRow) claimFixtureRow {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, "SELECT to_jsonb(c) ? 'handoff_started' FROM link_commands c WHERE id=$1", row.id) {
		t.Fatal("The command ledger lacks the handoff marker required by history admission.")
	}
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET handoff_started=true WHERE id=$1", row.id)
	return row
}

func historyStage(t *testing.T, f *presenceFixture, id, stream string, watermark int64, outcome string) claimFixtureRow {
	t.Helper()
	row := seedSettlementCommand(t, f, id, stream, restartAction(), time.Minute)
	seedJoinedStage(t, f, row.id, outcome, watermark)
	return row
}

func requireHistoryLog(t *testing.T, log *handshakeLog, msg, id string, fields ...string) {
	t.Helper()
	log.mu.Lock()
	defer log.mu.Unlock()
	for _, line := range strings.Split(log.log.String(), "\n") {
		attrs := strings.Fields(line)
		if !slices.Contains(attrs, "msg="+msg) || !slices.Contains(attrs, "machine_id="+id) ||
			slices.ContainsFunc(fields, func(field string) bool { return !slices.Contains(attrs, field) }) {
			continue
		}
		return
	}
	t.Errorf("The confirmed admission did not log %s with its expected fields.", msg)
}

func historyLogCount(log *handshakeLog, msg, id string) int {
	log.mu.Lock()
	defer log.mu.Unlock()
	count := 0
	for _, line := range strings.Split(log.log.String(), "\n") {
		attrs := strings.Fields(line)
		if slices.Contains(attrs, "msg="+msg) && slices.Contains(attrs, "machine_id="+id) {
			count++
		}
	}
	return count
}

func TestAdmissionRaisesHistoryMark(t *testing.T) {
	t.Parallel()
	logger, logs := historyLogger()
	var failAdmission atomic.Bool
	checked := make(chan int64, 2)
	f := newServerStreamFixture(t, handshakeFixtureOptions{logger: logger})
	f.svc.streaming.options.Commands = f.state
	m, key := f.register(t, "raise target")
	other, otherKey := f.register(t, "raise isolation control")
	f.approve(t, m.ID)
	seedAdmissionMark(t, f, m.ID, 5)
	seedAdmissionMark(t, f, other.ID, 4)
	run, newRun := fixtureStreamID(t), fixtureStreamID(t)
	newSettlementAudit(t, f.presenceFixture)
	registerRestartSettlement(t, f.presenceFixture, recordRestartSettlement)
	if err := f.state.RegisterPart(PartHooks{StreamAdmitted: func(ctx context.Context, tx *store.Tx, a Admission) error {
		if a.RunID != newRun {
			return nil
		}
		var count int64
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM fixture_settlements WHERE event_mark=8").Scan(&count); err != nil {
			return err
		}
		checked <- count
		if failAdmission.Load() {
			return errors.New("The fixture aborted after checking the covered settlements.")
		}
		return nil
	}}); err != nil {
		t.Fatal("The fixture could not register the downstream admission callback.")
	}

	// The incumbent answers heartbeats without claiming queued commands.
	incumbentFixture := *f
	incumbentFixture.svc = NewStreamingService(t.Context(), f.s, f.tokens, f.r, f.state, f.hub,
		f.svc.streaming.key, Options{Logger: logger})
	incumbentWire := steadyWire(t, &incumbentFixture, streamTestOptions{timeout: 30 * time.Second})
	incumbent := submitAdmission(t, f, incumbentWire, m.ID, key, run, 6)
	idle := f.wire(t, handshakeWireOptions{})
	requireAdmissionWelcome(t, incumbent, 5)
	awaitAdmissionPublication(t, f, m.ID)
	otherPeer := submitAdmission(t, f, idle, other.ID, otherKey, fixtureStreamID(t), 5)
	requireAdmissionWelcome(t, otherPeer, 4)
	awaitAdmissionPublication(t, f, other.ID)
	stream, otherStream := f.current(t, m.ID).StreamID, f.current(t, other.ID).StreamID
	seven := historyStage(t, f.presenceFixture, m.ID, stream, 7, "interrupted")
	eight := historyStage(t, f.presenceFixture, m.ID, stream, 8, "done")
	nine := historyStage(t, f.presenceFixture, m.ID, stream, 9, "failed")
	historyStage(t, f.presenceFixture, other.ID, otherStream, 7, "done")
	dispatched := seedSettlementCommand(t, f.presenceFixture, m.ID, stream, scanAction(), time.Minute)
	if storetest.Scalar[bool](t, f.obs, "SELECT to_jsonb(c) ? 'handoff_started' FROM link_commands c WHERE id=$1", dispatched.id) {
		historyMarked(t, f.presenceFixture, dispatched)
	}
	queued := queueSendRestart(t, f.presenceFixture, m.ID, 0)
	otherBefore := readAdmissionRows(t, f, other.ID)
	current := readAdmissionRows(t, f, m.ID)
	head := f.head(t)
	wire := steadyWire(t, f, streamTestOptions{})
	open := func() *openClientStream {
		return submitHistoryAdmission(t, f, wire, m.ID, key, newRun, 11, 8, 12, nil)
	}

	failAdmission.Store(true)
	requireOpenEnd(t, open(), connect.CodeUnavailable, openDatabase, "")
	if got := storetest.Receive(t, "the rollback callback observing the covered stages", checked); got != 2 {
		t.Error("The admission callback did not observe both covered settlements at mark eight.")
	}
	requireAdmissionUnchanged(t, f, m.ID, head, current)
	if logs.contains("msg=link_history_mark_raised") || logs.contains("msg=link_history_restored") ||
		settlementAuditCount(t, f.presenceFixture, seven.id)+settlementAuditCount(t, f.presenceFixture, eight.id) != 0 {
		t.Error("A reconciliation diagnostic or settlement escaped rollback.")
	}
	recoveryHeartbeat(t, incumbent)

	failAdmission.Store(false)
	head = f.head(t)
	peer := open()
	// A failed mark assertion ends this case before replay is attempted against the old server.
	welcome := requireWelcome(t, peer)
	if welcome.GetLastEventNumber() != 8 || eventMark(t, f.presenceFixture, m.ID) != 8 {
		t.Fatal("Welcome did not carry the mark raised atomically to eight.")
	}
	if got := storetest.Receive(t, "the retry callback observing the settlements", checked); got != 2 {
		t.Error("The successful retry did not visit both covered settlements.")
	}
	requireHistoryLog(t, logs, "link_history_mark_raised", m.ID, "old_mark=5", "new_mark=8")
	requireAdmissionRun(t, f, m.ID, newRun, run, 11)
	awaitAdmissionPublication(t, f, m.ID)
	f.requireSaved(t, head, m.ID)
	requireSettlementTerminal(t, f.presenceFixture, seven.id, "interrupted")
	requireSettlementTerminal(t, f.presenceFixture, eight.id, "done")
	watermark7, watermark8 := int64(7), int64(8)
	requireSettlementAudit(t, f.presenceFixture, seven.id, OutcomeInterrupted, &watermark7, 8)
	requireSettlementAudit(t, f.presenceFixture, eight.id, OutcomeDone, &watermark8, 8)
	if !hasSettlementStage(t, f.presenceFixture, nine.id, "failed", 9) || readAdmissionRows(t, f, other.ID) != otherBefore {
		t.Error("The raise consumed the retained suffix or touched the other authenticated machine.")
	}
	if result := readCommandResult(t, f.presenceFixture, dispatched.id); result.outcome != "" || !result.hasPayload {
		t.Error("A raise without a reset settled result-free work that already reached transport.")
	}
	if historyLogCount(logs, "link_history_restored", m.ID) != 0 {
		t.Error("The mark-only admission emitted a reset diagnostic.")
	}
	requireClaimStored(t, f.presenceFixture, queued.id, "", 1)
	sendHandshake(t, peer, eventFrame(factsEvent(9, "Retained facts")))
	requireEventAck(t, peer, 9)
	requireClaimStored(t, f.presenceFixture, queued.id, "", 1)
	sendHandshake(t, peer, eventFrame(harnessEvent(10)))
	requireEventAck(t, peer, 10)
	readJoinedCommand(t, peer, dispatched, 2)
	requireRunGateRestart(t, peer, queued, 1)
	requireAdmissionRun(t, f, m.ID, newRun, newRun, 11)
	requireSettlementTerminal(t, f.presenceFixture, nine.id, "failed")
	requireOpenEnd(t, incumbent, connect.CodeAborted, openReplaced, "")

	t.Run("first admission and raised mark exception", func(t *testing.T) {
		// Serial. The cases share the machine fixture and its state.
		machine, private := f.register(t, "first history admission")
		firstRun := fixtureStreamID(t)
		s := submitHistoryAdmission(t, f, idle, machine.ID, private, firstRun, 5, 8, 12, nil)
		requireAdmissionWelcome(t, s, 8)
		requireAdmissionRun(t, f, machine.ID, firstRun, firstRun, 5)
		requireHistoryLog(t, logs, "link_history_mark_raised", machine.ID, "old_mark=0", "new_mark=8")
		if historyLogCount(logs, "link_history_restored", machine.ID) != 0 {
			t.Error("The first run at or below the newly raised mark reset instead of becoming ready.")
		}
	})
}

func TestAdmissionResetsUnreachableHistory(t *testing.T) {
	t.Parallel()
	for _, fence := range []string{"pending boundary", "waiting result"} {
		for _, tc := range []struct {
			name                                                 string
			mark, first, acknowledged, last, welcome, priorFence uint64
			reset, sameRun                                       bool
		}{
			{"last below fence", 10, 12, 0, 11, 10, 13, true, false},
			{"first at fence", 10, 13, 0, 15, 10, 13, true, false},
			{"own prefix ready", 10, 11, 0, 11, 10, 13, true, false},
			{"fit above fence", 10, 14, 0, 15, 10, 13, false, false},
			{"raise and reset", 5, 11, 8, 12, 8, 13, true, false},
			{"raise and reset on first below fence", 5, 8, 9, 15, 9, 12, true, false},
			{"latest reconnect", 10, 12, 0, 11, 10, 13, true, true},
		} {
			// A run's own first number and last number cannot satisfy this case for its own pending fence.
			if tc.sameRun && fence == "pending boundary" {
				continue
			}
			t.Run(fence+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				logger, logs := historyLogger()
				f := newServerStreamFixture(t, handshakeFixtureOptions{logger: logger})
				f.svc.streaming.options.Commands = f.state
				m, key := f.register(t, "unreachable replay fence")
				f.approve(t, m.ID)
				seedAdmissionMark(t, f, m.ID, tc.mark)
				idle := f.wire(t, handshakeWireOptions{})
				a, b := fixtureStreamID(t), fixtureStreamID(t)
				first := tc.mark + 1
				if fence == "pending boundary" {
					first = tc.priorFence + 1
				} else if tc.sameRun {
					first = tc.first
				}
				incumbent := submitAdmission(t, f, idle, m.ID, key, a, first)
				requireAdmissionWelcome(t, incumbent, tc.mark)
				awaitAdmissionPublication(t, f, m.ID)
				stream := f.current(t, m.ID).StreamID
				var stage claimFixtureRow
				if fence == "waiting result" {
					stage = historyStage(t, f.presenceFixture, m.ID, stream, int64(tc.priorFence), "interrupted")
				}
				if tc.sameRun {
					b = a
				}
				queued := queueSendRestart(t, f.presenceFixture, m.ID, 0)
				peer := submitHistoryAdmission(t, f, steadyWire(t, f, streamTestOptions{}), m.ID, key, b,
					tc.first, tc.acknowledged, tc.last, nil)
				if requireWelcome(t, peer).GetLastEventNumber() != tc.welcome ||
					eventMark(t, f.presenceFixture, m.ID) != tc.welcome {
					t.Fatal("The admission did not preserve or raise the mark before applying its own replay gate.")
				}
				if tc.reset {
					requireHistoryLog(t, logs, "link_history_restored", m.ID,
						fmt.Sprintf("mark=%d", tc.welcome), fmt.Sprintf("client_last_event_number=%d", tc.last))
				} else if historyLogCount(logs, "link_history_restored", m.ID) != 0 {
					t.Error("The fit control unexpectedly reset the machine.")
				}
				if stage.id != "" {
					if tc.reset {
						requireSettlementTerminal(t, f.presenceFixture, stage.id, "interrupted")
					} else if !hasSettlementStage(t, f.presenceFixture, stage.id, "interrupted", int64(tc.priorFence)) {
						t.Error("The fit admission consumed a retained stage.")
					}
				}
				requireClaimStored(t, f.presenceFixture, queued.id, "", 1)
				if tc.first <= tc.welcome+1 {
					requireAdmissionRun(t, f, m.ID, b, b, tc.first)
					recoveryHeartbeat(t, peer)
				}
				for n := tc.welcome + 1; n < tc.first; n++ {
					sendHandshake(t, peer, eventFrame(factsEvent(n, "Replayed retained facts")))
					requireEventAck(t, peer, n)
					if n+1 < tc.first {
						requireClaimStored(t, f.presenceFixture, queued.id, "", 1)
					}
				}
				requireRunGateRestart(t, peer, queued, 1)
				requireAdmissionRun(t, f, m.ID, b, b, tc.first)
			})
		}
	}
}

func TestAdmissionResetsOlderClientHistory(t *testing.T) {
	t.Parallel()
	logger, logs := historyLogger()
	f := newServerStreamFixture(t, handshakeFixtureOptions{logger: logger})
	f.svc.streaming.options.Commands = f.state
	m, key := f.register(t, "older client")
	f.approve(t, m.ID)
	seedAdmissionMark(t, f, m.ID, 10)
	newSettlementAudit(t, f.presenceFixture)
	outboxFixtureExec(t, f.obs, "ALTER TABLE fixture_settlements ADD COLUMN ordinal bigint GENERATED ALWAYS AS IDENTITY")
	registerRestartSettlement(t, f.presenceFixture, recordRestartSettlement)

	idle := f.wire(t, handshakeWireOptions{})

	run := fixtureStreamID(t)
	ready := make(chan RunChange, 2)
	if err := f.state.RegisterPart(PartHooks{RunChanged: func(_ context.Context, _ *store.Tx, c RunChange) error {
		ready <- c
		return nil
	}}); err != nil {
		t.Fatal("The fixture could not register its ready callback.")
	}

	before := submitAdmission(t, f, idle, m.ID, key, fixtureStreamID(t), 14)
	requireAdmissionWelcome(t, before, 10)
	awaitAdmissionPublication(t, f, m.ID)
	oldStream := f.current(t, m.ID).StreamID
	later := historyStage(t, f.presenceFixture, m.ID, oldStream, 13, "done")
	earlier := historyStage(t, f.presenceFixture, m.ID, oldStream, 10, "interrupted")
	handedScan := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, oldStream, scanAction(), time.Minute))
	handedRestart := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, oldStream, restartAction(), time.Minute))
	noFrame := historyMarked(t, f.presenceFixture, seedClaimRow(t, f.presenceFixture, m.ID, restartAction(), time.Now().Add(time.Minute)))
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id=$2, dispatched=false, attempt=2 WHERE id=$1", noFrame.id, oldStream)
	queued := seedClaimRow(t, f.presenceFixture, m.ID, scanAction(), time.Now().Add(time.Minute))
	claimed := seedClaimRow(t, f.presenceFixture, m.ID, restartAction(), time.Now().Add(time.Minute))
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id=$2 WHERE id=$1", claimed.id, oldStream)
	standing := seedClaimRow(t, f.presenceFixture, m.ID, standingAction(), time.Now().Add(time.Minute))

	web := newRecoveryMachinesClient(t, f)
	client := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
	open := func() *openClientStream { return submitHistoryAdmission(t, f, client, m.ID, key, run, 6, 0, 5, nil) }
	peer := open()
	requireAdmissionWelcome(t, peer, 10)
	requireHistoryLog(t, logs, "link_history_restored", m.ID, "mark=10", "client_last_event_number=5")
	requireAdmissionRun(t, f, m.ID, run, run, 6)
	change := storetest.Receive(t, "the ready callback after reset", ready)
	if change.RunID != run || change.FirstEventNumber != 6 {
		t.Error("The reset did not promote its own admitted boundary.")
	}
	if got := storetest.Rows[string](t, f.obs, "SELECT command_id FROM fixture_settlements ORDER BY ordinal"); !slices.Equal(got, []string{earlier.id, later.id, handedRestart.id, noFrame.id}) {
		t.Error("Reset did not settle stages before result-free commands in watermark and sequence order.")
	}
	for _, row := range []claimFixtureRow{handedScan, handedRestart, noFrame} {
		requireSettlementTerminal(t, f.presenceFixture, row.id, "history_restored")
	}
	for _, row := range []claimFixtureRow{handedRestart, noFrame} {
		requireSettlementAudit(t, f.presenceFixture, row.id, SettlementOutcome("history_restored"), nil, 10)
	}
	watermark10, watermark13 := int64(10), int64(13)
	requireSettlementAudit(t, f.presenceFixture, earlier.id, OutcomeInterrupted, &watermark10, 10)
	requireSettlementAudit(t, f.presenceFixture, later.id, OutcomeDone, &watermark13, 10)
	requireHandoff(t, f.presenceFixture, queued.id, false, false)
	requireHandoff(t, f.presenceFixture, claimed.id, false, false)
	readJoinedCommand(t, peer, standing, 1)
	finishAdmissionPeer(t, peer)
	peer = open()
	requireAdmissionWelcome(t, peer, 10)
	readJoinedCommand(t, peer, standing, 2)
	recoveryHeartbeat(t, peer)
	readJoinedCommand(t, peer, queued, 1)
	readJoinedCommand(t, peer, claimed, 2)
	storetest.Poll(t, "the queued scan's dispatch before its result", func() bool {
		return storetest.Scalar[bool](t, f.obs, "SELECT dispatched FROM link_commands WHERE id=$1", queued.id)
	})
	sendJoinedResult(t, peer, settlementFrame(queued.id, 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, 10))
	recoveryHeartbeat(t, peer)
	requireSettlementTerminal(t, f.presenceFixture, queued.id, "done")
	if settlementAuditCount(t, f.presenceFixture, handedRestart.id) != 1 || settlementAuditCount(t, f.presenceFixture, noFrame.id) != 1 || len(ready) != 0 {
		t.Error("Redial repeated a history settlement or ready callback.")
	}
	sendHandshake(t, peer, eventFrame(factsEvent(11, "Fresh facts after reset")))
	requireEventAck(t, peer, 11)
	sendHandshake(t, peer, eventFrame(harnessEvent(12)))
	requireEventAck(t, peer, 12)
	requireRunGateFacts(t, f, m.ID, "Fresh facts after reset")
	projected := recoverySnapshot(t, web.watch(t), m.ID)
	if projected.GetState() != webv1.ClientState_CLIENT_STATE_ONLINE {
		t.Error("The restored machine did not become Online after its fresh reports.")
	}
	record := projected.ProtoReflect()
	if flag := record.Descriptor().Fields().ByNumber(19); flag != nil && record.Get(flag).Bool() {
		t.Error("The website projection still sets the retired history warning.")
	}
	if storetest.Scalar[bool](t, f.obs, "SELECT to_jsonb(m) ? 'recovery_set_generation' FROM link_machines m WHERE machine_id=$1", m.ID) {
		t.Error("The Link schema still keeps the retired history warning column.")
	}
}

func TestHistoryRestoredSurvivesCommandSweep(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "sweep restored command")
	f.approve(t, m.ID)
	seedAdmissionMark(t, f, m.ID, 10)
	newSettlementAudit(t, f.presenceFixture)
	registerRestartSettlement(t, f.presenceFixture, recordRestartSettlement)
	wire := f.wire(t, handshakeWireOptions{})
	incumbent := submitAdmission(t, f, wire, m.ID, key, fixtureStreamID(t), 11)
	requireAdmissionWelcome(t, incumbent, 10)
	awaitAdmissionPublication(t, f, m.ID)
	stream := f.current(t, m.ID).StreamID
	restored := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, restartAction(), -48*time.Hour))
	expiring := seedSettlementCommand(t, f.presenceFixture, m.ID, stream, restartAction(), -48*time.Hour)
	reset := submitHistoryAdmission(t, f, wire, m.ID, key, fixtureStreamID(t), 1, 0, 0, nil)
	requireAdmissionWelcome(t, reset, 10)
	finished := requireSettlementTerminal(t, f.presenceFixture, restored.id, "history_restored")
	if err := f.state.SweepCommands(t.Context()); err != nil {
		t.Fatal("The pending command sweep failed.")
	}
	requireSettlementTerminal(t, f.presenceFixture, expiring.id, "timed_out")
	if got := requireSettlementTerminal(t, f.presenceFixture, restored.id, "history_restored"); !got.Equal(finished) {
		t.Error("The pending timeout sweep changed the previous history failure.")
	}
	// Shift both timestamps together once the failed-request deadline exists.
	if storetest.Scalar[bool](t, f.obs, "SELECT to_jsonb(c) ? 'failed_request_until' FROM link_commands c WHERE id=$1", restored.id) {
		outboxFixtureExec(t, f.obs, `UPDATE link_commands SET finished_at=finished_at-interval '8 days',
			failed_request_until=failed_request_until-interval '8 days' WHERE id=$1`, restored.id)
	} else {
		outboxFixtureExec(t, f.obs, "UPDATE link_commands SET finished_at=finished_at-interval '8 days' WHERE id=$1", restored.id)
	}
	if err := f.state.SweepCommands(t.Context()); err != nil {
		t.Fatal("The terminal command retention pass failed.")
	}
	if storetest.Scalar[bool](t, f.obs, "SELECT EXISTS (SELECT FROM link_commands WHERE id=$1)", restored.id) ||
		settlementAuditCount(t, f.presenceFixture, restored.id) != 1 {
		t.Error("Retention did not delete the aged terminal row without settling it again.")
	}
}
