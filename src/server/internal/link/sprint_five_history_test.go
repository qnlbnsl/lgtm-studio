package link

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The fixture stands in for an owner that saves settlement evidence in the Link write.
func newSprintFiveHistoryAudit(t *testing.T, f *presenceFixture, hooks PartHooks, after func(context.Context, *store.Tx, Settlement) error) {
	t.Helper()
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_history_effects (
		ordinal bigint GENERATED ALWAYS AS IDENTITY,
		command_id text PRIMARY KEY,
		machine_id text NOT NULL,
		outcome text NOT NULL,
		watermark bigint,
		deferred boolean NOT NULL,
		refresh boolean NOT NULL,
		event_mark bigint NOT NULL
	)`)
	record := func(ctx context.Context, tx *store.Tx, settlement Settlement) error {
		tag, err := tx.Exec(ctx, `INSERT INTO fixture_history_effects
			(command_id, machine_id, outcome, watermark, deferred, refresh, event_mark)
			SELECT c.id, c.machine_id, c.outcome, $4, $5, $6, m.event_mark
			FROM link_commands c JOIN link_machines m USING (machine_id)
			WHERE c.id=$1 AND c.machine_id=$2 AND c.outcome=$3 AND c.finished_at IS NOT NULL
			  AND c.payload IS NULL AND c.staged_outcome IS NULL AND c.staged_event_number IS NULL`,
			settlement.Command.GetId(), settlement.MachineID, settlement.Outcome, settlement.LastEventNumber,
			settlement.DeferForAgentStarts, UseFeedRefresh(ctx))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return store.NewDomainError("The settlement callback could not see its terminal ledger row.")
		}
		if after == nil {
			return nil
		}
		return after(ctx, tx, settlement)
	}
	hooks.CommandSettled = map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
		"scan_harnesses": record, "restart": record, CommandLookAtFolder: record,
	}
	for _, action := range sprintFiveActionCases() {
		hooks.CommandSettled[action.kind] = record
	}
	if err := f.state.RegisterPart(hooks); err != nil {
		t.Fatal("The fixture could not register its history owner.")
	}
}

type sprintFiveHistoryEffect struct {
	outcome  SettlementOutcome
	deferred bool
	refresh  bool
	mark     uint64
}

func requireSprintFiveHistoryEffect(t *testing.T, f *presenceFixture, machineID, commandID string, want sprintFiveHistoryEffect, watermark *uint64) {
	t.Helper()
	var got sprintFiveHistoryEffect
	var gotWatermark *uint64
	err := f.obs.QueryRow(t.Context(), `SELECT outcome, deferred, refresh, event_mark, watermark
		FROM fixture_history_effects WHERE command_id=$1 AND machine_id=$2`, commandID, machineID).
		Scan(&got.outcome, &got.deferred, &got.refresh, &got.mark, &gotWatermark)
	if err != nil {
		t.Fatal("The settlement callback did not save its effect in the applying write.")
	}
	if got.outcome != want.outcome || got.mark != want.mark ||
		(gotWatermark == nil) != (watermark == nil) || (gotWatermark != nil && watermark != nil && *gotWatermark != *watermark) {
		t.Error("The settlement callback changed the outcome, watermark or applied mark.")
	}
	if got.deferred != want.deferred {
		t.Errorf("The settlement defer flag was %t. Want %t.", got.deferred, want.deferred)
	}
	if got.refresh != want.refresh {
		t.Errorf("The settlement feed refresh policy was %t. Want %t.", got.refresh, want.refresh)
	}
}

func seedSprintFiveHistoryStage(t *testing.T, f *presenceFixture, machineID, streamID string, action sprintFiveActionCase, watermark uint64) claimFixtureRow {
	t.Helper()
	row := historyMarked(t, f, seedSettlementCommand(t, f, machineID, streamID, action.action, time.Hour))
	requireResultError(t, f, machineID, streamID, settlementFrame(row.id, 1, action.result, watermark), nil)
	if !hasSettlementStage(t, f, row.id, string(action.outcome), int64(watermark)) {
		t.Fatal("The scripted result did not stage at its future watermark.")
	}
	return row
}

func TestSprintFiveHistoryResetSettlements(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                        string
		oldFirst, first, last, wait uint64
	}{
		{"current mark", 11, 10, 9, 0},
		{"waiting result", 11, 12, 12, 13},
		{"pending prior run", 14, 12, 12, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const mark = 10
			f := newServerStreamFixture(t, handshakeFixtureOptions{})
			m, key := f.register(t, "history reset settlements")
			f.approve(t, m.ID)
			seedAdmissionMark(t, f, m.ID, mark)
			var failOnce atomic.Bool
			var failed atomic.Bool
			newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{}, func(_ context.Context, _ *store.Tx, event Settlement) error {
				if event.Outcome == OutcomeHistoryRestored && event.Command.GetPrompt() != nil && failOnce.CompareAndSwap(true, false) {
					failed.Store(true)
					return errors.New("The settlement fixture aborted the admitting write.")
				}
				return nil
			})
			wire := f.wire(t, handshakeWireOptions{})
			oldRun := fixtureStreamID(t)
			old := submitAdmission(t, f, wire, m.ID, key, oldRun, tc.oldFirst)
			requireAdmissionWelcome(t, old, mark)
			awaitAdmissionPublication(t, f, m.ID)
			stream := f.current(t, m.ID).StreamID
			actions := sprintFiveActionCases()
			start, prompt, cancel := actions[0].action, actions[1].action, actions[2]
			cancel.result, cancel.outcome = linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED, OutcomeInterrupted
			var known claimFixtureRow
			if tc.wait != 0 {
				known = seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, stream, cancel, tc.wait)
			}
			handed := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, prompt, time.Hour))
			sticky := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, prompt, time.Hour))
			outboxFixtureExec(t, f.obs, "UPDATE link_commands SET dispatched=false, attempt=2 WHERE id=$1", sticky.id)
			scan := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, scanAction(), time.Hour))
			restart := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, restartAction(), time.Hour))
			lookAction := folderAction(fixtureStreamID(t), "/fixture/look")
			look := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, lookAction, time.Hour))
			claimed := seedClaimRow(t, f.presenceFixture, m.ID, prompt, scan.expires)
			outboxFixtureExec(t, f.obs, "UPDATE link_commands SET sent_stream_id=$2 WHERE id=$1", claimed.id, stream)
			standing := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, standingAction(), time.Hour))
			unoffered := seedClaimRow(t, f.presenceFixture, m.ID, start, scan.expires)

			run := fixtureStreamID(t)
			open := func() *openClientStream {
				return submitHistoryAdmission(t, f, wire, m.ID, key, run, tc.first, 0, tc.last, nil)
			}
			head, before := f.head(t), readAdmissionRows(t, f, m.ID)
			failOnce.Store(true)
			requireOpenEnd(t, open(), connect.CodeUnavailable, openDatabase, "")
			if !failed.Load() || storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_history_effects") != 0 {
				t.Error("The failed owner did not roll back the earlier settlement effects.")
			}
			requireAdmissionUnchanged(t, f, m.ID, head, before)

			peer := open()
			requireAdmissionWelcome(t, peer, mark)
			awaitAdmissionPublication(t, f, m.ID)
			newStream := f.current(t, m.ID).StreamID
			if newStream == stream || eventMark(t, f.presenceFixture, m.ID) != mark {
				t.Error("The reset did not replace the stream while preserving the mark.")
			}
			ready := run
			if tc.first > mark+1 {
				ready = ""
				if tc.oldFirst <= mark+1 {
					ready = oldRun
				}
			}
			requireAdmissionRun(t, f, m.ID, run, ready, tc.first)

			var wantOrder []string
			finishTimes := make(map[string]time.Time)
			if known.id != "" {
				wantOrder = append(wantOrder, known.id)
				finishTimes[known.id] = requireSettlementTerminal(t, f.presenceFixture, known.id, "interrupted")
				requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, known.id,
					sprintFiveHistoryEffect{outcome: OutcomeInterrupted, deferred: true, refresh: true, mark: mark}, &tc.wait)
			}
			for _, row := range []claimFixtureRow{handed, sticky, scan, restart, look} {
				wantOrder = append(wantOrder, row.id)
				finishTimes[row.id] = requireSettlementTerminal(t, f.presenceFixture, row.id, "history_restored")
				requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, row.id,
					sprintFiveHistoryEffect{outcome: OutcomeHistoryRestored, deferred: row.id == handed.id || row.id == sticky.id, refresh: true, mark: mark}, nil)
			}
			requireClaimStored(t, f.presenceFixture, claimed.id, stream, 1)
			requireHandoff(t, f.presenceFixture, claimed.id, false, false)
			requireClaimStored(t, f.presenceFixture, unoffered.id, "", 1)
			requireHandoff(t, f.presenceFixture, unoffered.id, false, false)
			requireHandoff(t, f.presenceFixture, standing.id, true, true)
			if got := storetest.Rows[string](t, f.obs, "SELECT command_id FROM fixture_history_effects ORDER BY ordinal"); !slices.Equal(got, wantOrder) {
				t.Error("The reset did not settle the known stage before handoffs in queue order.")
			}

			projected := recoverySnapshot(t, newRecoveryMachinesClient(t, f).watch(t), m.ID)
			notices := projected.GetFailedRequests()
			var ids []string
			for _, notice := range notices {
				switch {
				case notice.GetId() == scan.id && notice.GetKind() == historyScanKind:
					ids = append(ids, scan.id)
				case notice.GetId() == restart.id && notice.GetKind() == historyRestartKind:
					ids = append(ids, restart.id)
				default:
					t.Error("A failed machine request had an unexpected action or identifier.")
				}
			}
			if len(ids) != 2 || !slices.Contains(ids, scan.id) || !slices.Contains(ids, restart.id) {
				t.Error("The machine bell did not keep exactly the handed-over scan and restart.")
			}

			finishAdmissionPeer(t, peer)
			requireAdmissionWelcome(t, open(), mark)
			if got := storetest.Rows[string](t, f.obs, "SELECT command_id FROM fixture_history_effects ORDER BY ordinal"); !slices.Equal(got, wantOrder) {
				t.Error("Replacement repeated a committed history settlement.")
			}
			for id, finished := range finishTimes {
				got := storetest.Scalar[time.Time](t, f.obs, "SELECT finished_at FROM link_commands WHERE id=$1", id)
				if !got.Equal(finished) {
					t.Error("Replacement changed a terminal command's finish time.")
				}
			}
			wantQueue := []string{claimed.id, standing.id, unoffered.id}
			if got := storetest.Rows[string](t, f.obs, `SELECT id FROM link_commands
				WHERE machine_id=$1 AND outcome IS NULL ORDER BY seq`, m.ID); !slices.Equal(got, wantQueue) {
				t.Error("Replacement left the wrong commands eligible for retry.")
			}
		})
	}
}

func TestSprintFiveHistoryRaisedMark(t *testing.T) {
	t.Parallel()
	for _, alsoReset := range []bool{false, true} {
		name := "raise and replay"
		if alsoReset {
			name = "raise before reset"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReportFixture(t, handshakeFixtureOptions{})
			m, key := f.register(t, name)
			f.approve(t, m.ID)
			seedAdmissionMark(t, f, m.ID, 5)
			newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{
				ReportApplied: map[ReportKind]reportHook{ReportTurnEnded: reportOwner(ReportTurnEnded)},
			}, nil)
			wire := f.wire(t, handshakeWireOptions{})
			run := fixtureStreamID(t)
			incumbent := submitAdmission(t, f, wire, m.ID, key, run, 6)
			requireAdmissionWelcome(t, incumbent, 5)
			awaitAdmissionPublication(t, f, m.ID)
			stream := f.current(t, m.ID).StreamID
			cases := sprintFiveActionCases()
			prompt := cases[1]
			prompt.result, prompt.outcome = linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, OutcomeDone
			laterMark := uint64(10)
			if alsoReset {
				laterMark = 13
			}
			// Create the later command first so callback order cannot follow enqueue order alone.
			later := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, stream, prompt, laterMark)
			coveredMark := uint64(8)
			covered := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, stream, cases[0], coveredMark)
			unknown := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, stream, cases[3].action, time.Hour))

			admittedRun, first := run, uint64(6)
			if alsoReset {
				admittedRun, first = fixtureStreamID(t), 8
			}
			peer := submitHistoryAdmission(t, f, steadyWire(t, f, streamTestOptions{}), m.ID, key, admittedRun, first, 8, 12, nil)
			requireAdmissionWelcome(t, peer, 8)
			requireAdmissionRun(t, f, m.ID, admittedRun, admittedRun, first)
			requireSettlementTerminal(t, f.presenceFixture, covered.id, "done")
			requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, covered.id,
				sprintFiveHistoryEffect{outcome: OutcomeDone, deferred: true, refresh: true, mark: 8}, &coveredMark)
			wantOrder := []string{covered.id, later.id}
			if alsoReset {
				requireSettlementTerminal(t, f.presenceFixture, unknown.id, "history_restored")
				requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, unknown.id,
					sprintFiveHistoryEffect{outcome: OutcomeHistoryRestored, refresh: true, mark: 8}, nil)
				requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, later.id,
					sprintFiveHistoryEffect{outcome: OutcomeDone, deferred: true, refresh: true, mark: 8}, &laterMark)
				wantOrder = append(wantOrder, unknown.id)
			} else {
				requireHandoff(t, f.presenceFixture, unknown.id, true, true)
				if !hasSettlementStage(t, f.presenceFixture, later.id, "done", int64(laterMark)) ||
					storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_history_effects") != 1 {
					t.Error("The raise settled work beyond the acknowledged floor.")
				}
				// The retained turn belongs to a different lead than either command.
				otherLead := numberedReport(sprintFiveReportCases()[3].event, 9)
				otherLead.GetTurnEnded().AgentId = fixtureStreamID(t)
				otherLead.GetTurnEnded().StartId = fixtureStreamID(t)
				otherLead.GetTurnEnded().RunId = run
				head := f.head(t)
				sendHandshake(t, peer, eventFrame(otherLead))
				requireEventAck(t, peer, 9)
				requireReportEffect(t, f, m.ID, ReportTurnEnded, otherLead, head)
				if !hasSettlementStage(t, f.presenceFixture, later.id, "done", int64(laterMark)) {
					t.Error("Another lead's retained report settled the prompt before its watermark.")
				}
				sendHandshake(t, peer, eventFrame(factsEvent(laterMark, "Unrelated retained facts")))
				requireEventAck(t, peer, laterMark)
				requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, later.id,
					sprintFiveHistoryEffect{outcome: OutcomeDone, mark: laterMark}, &laterMark)

				// Settle the covered stage before using the remaining stages to detect a reset.
				exceptionMark := uint64(11)
				currentStream := f.current(t, m.ID).StreamID
				exception := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, currentStream, cases[2], exceptionMark)
				newRun := fixtureStreamID(t)
				newPeer := submitHistoryAdmission(t, f, wire, m.ID, key, newRun, exceptionMark, exceptionMark, 12, nil)
				requireAdmissionWelcome(t, newPeer, exceptionMark)
				requireAdmissionRun(t, f, m.ID, newRun, newRun, exceptionMark)
				requireSettlementTerminal(t, f.presenceFixture, exception.id, string(cases[2].outcome))
				requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, exception.id,
					sprintFiveHistoryEffect{outcome: cases[2].outcome, deferred: true, refresh: true, mark: exceptionMark}, &exceptionMark)
				requireHandoff(t, f.presenceFixture, unknown.id, true, true)
				wantOrder = append(wantOrder, exception.id)
			}
			requireSettlementTerminal(t, f.presenceFixture, later.id, "done")
			if got := storetest.Rows[string](t, f.obs, "SELECT command_id FROM fixture_history_effects ORDER BY ordinal"); !slices.Equal(got, wantOrder) {
				t.Error("The raised mark and the retained suffix settled in the wrong order.")
			}
		})
	}
}

func TestSprintFiveSettlementDeferMatrix(t *testing.T) {
	t.Parallel()
	modes := []struct {
		name    string
		outcome SettlementOutcome
		repair  bool
		refresh bool
		mark    uint64
	}{
		{name: "direct"},
		{name: "staged replay", refresh: true, mark: 1},
		{name: "timeout batch", outcome: OutcomeTimedOut, refresh: true},
		{name: "removal", outcome: OutcomeRemoved, refresh: true},
		{name: "raised stage", repair: true, refresh: true, mark: 1},
		{name: "reset stage", repair: true, refresh: true},
		{name: "reset unknown", outcome: OutcomeHistoryRestored, repair: true, refresh: true, mark: 1},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			f := newPresenceFixture(t, nil)
			m := f.machine(t, make([]byte, 32), "settlement matrix")
			f.approve(t, m.ID)
			newSprintFiveHistoryAudit(t, f, PartHooks{}, nil)
			stream := f.admit(t, m.ID, 1)
			actions := append(sprintFiveActionCases(), sprintFiveActionCase{
				kind: CommandLookAtFolder, label: "look_at_folder", action: folderAction(fixtureStreamID(t), "/fixture/look"),
				result: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, outcome: OutcomeDone,
			})
			rows := make([]claimFixtureRow, 0, len(actions))
			for _, action := range actions {
				switch mode.name {
				case "staged replay", "raised stage", "reset stage":
					rows = append(rows, seedSprintFiveHistoryStage(t, f, m.ID, stream.ID, action, 1))
				default:
					remaining := time.Hour
					if mode.outcome == OutcomeTimedOut {
						remaining = -48 * time.Hour
					}
					row := historyMarked(t, f, seedSettlementCommand(t, f, m.ID, stream.ID, action.action, remaining))
					if mode.name == "direct" {
						requireResultError(t, f, m.ID, stream.ID, settlementFrame(row.id, 1, action.result, 0), nil)
					}
					rows = append(rows, row)
				}
			}
			switch mode.name {
			case "staged replay", "reset unknown":
				applySprintFiveHistoryEvent(t, f, m.ID, stream.ID, factsEvent(1, "Settlement matrix facts"))
			case "timeout batch":
				if err := f.state.SweepCommands(t.Context()); err != nil {
					t.Fatal("The command timeout batch did not commit.")
				}
			case "removal":
				owner := machines.NewService(f.s, nil, f.r, nil).WithLink(f.state)
				if _, err := owner.RemoveClient(t.Context(), connect.NewRequest(&webv1.RemoveClientRequest{Id: m.ID})); err != nil {
					t.Fatal("Removal did not commit the pending settlements.")
				}
			}
			if mode.repair {
				announcement := RunAnnouncement{ID: fixtureStreamID(t), FirstEventNumber: 1}
				if mode.name == "raised stage" {
					announcement.AcknowledgedEventNumber, announcement.LastEventNumber = 1, 1
				}
				next, err := f.state.BecomeCurrent(t.Context(), m.ID, fixtureStreamID(t), presenceAddress, announcement)
				if err != nil || next.Mark != mode.mark {
					t.Fatal("Repair did not admit the replacement with the expected mark.")
				}
			}
			for i, action := range actions {
				t.Run(action.label, func(t *testing.T) {
					// Serial. The cases share the history and settlement state.
					outcome := mode.outcome
					var watermark *uint64
					if outcome == "" {
						outcome = action.outcome
						n := uint64(1)
						if mode.name == "direct" {
							n = 0
						}
						watermark = &n
					}
					deferred := mode.repair && (action.kind == CommandStartAgent || action.kind == CommandPrompt ||
						action.kind == CommandCancelTurn || action.kind == CommandMakeRepository)
					requireSettlementTerminal(t, f, rows[i].id, string(outcome))
					requireSprintFiveHistoryEffect(t, f, m.ID, rows[i].id,
						sprintFiveHistoryEffect{outcome: outcome, deferred: deferred, refresh: mode.refresh, mark: mode.mark}, watermark)
					if storetest.Scalar[bool](t, f.obs, "SELECT failed_request_until IS NOT NULL FROM link_commands WHERE id=$1", rows[i].id) {
						t.Error("The settlement added an action to the machine bell.")
					}
				})
			}
		})
	}

	t.Run("pending effect survives lost Welcome", testSprintFivePendingEffectAtLostWelcome)
}

func testSprintFivePendingEffectAtLostWelcome(t *testing.T) {
	t.Parallel()
	var arm atomic.Bool
	reached := make(chan struct{}, 1)
	hold, release := storetest.Signal(t)
	defer release()
	f := newServerStreamFixture(t, handshakeFixtureOptions{seams: Seams{AfterAdmission: func(ctx context.Context, _ string) {
		if arm.CompareAndSwap(true, false) {
			reached <- struct{}{}
			select {
			case <-hold:
			case <-ctx.Done():
			}
		}
	}}})
	m, key := f.register(t, "lost Welcome with a pending effect")
	f.approve(t, m.ID)
	newSprintFiveHistoryAudit(t, f.presenceFixture, PartHooks{}, nil)
	wire := f.wire(t, handshakeWireOptions{})
	incumbent := submitAdmission(t, f, wire, m.ID, key, fixtureStreamID(t), 1)
	requireAdmissionWelcome(t, incumbent, 0)
	awaitAdmissionPublication(t, f, m.ID)
	stream := f.current(t, m.ID).StreamID
	creation := sprintFiveActionCases()[5]
	row := seedSprintFiveHistoryStage(t, f.presenceFixture, m.ID, stream, creation, 1)
	run := fixtureStreamID(t)
	open := func() *openClientStream {
		return submitHistoryAdmission(t, f, wire, m.ID, key, run, 1, 0, 0, nil)
	}
	arm.Store(true)
	peer := open()
	storetest.Receive(t, "the committed history repair before Welcome", reached)
	if err := peer.CloseResponse(); err != nil {
		t.Fatal("The scripted peer could not discard the pending Welcome.")
	}
	release()
	finished := requireSettlementTerminal(t, f.presenceFixture, row.id, "done")
	watermark := uint64(1)
	want := sprintFiveHistoryEffect{outcome: OutcomeDone, deferred: true, refresh: true}
	requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, row.id, want, &watermark)
	requireAdmissionWelcome(t, open(), 0)
	requireSprintFiveHistoryEffect(t, f.presenceFixture, m.ID, row.id, want, &watermark)
	if got := requireSettlementTerminal(t, f.presenceFixture, row.id, "done"); !got.Equal(finished) {
		t.Error("Redial changed the finish time of the result already committed before Welcome.")
	}
}

func applySprintFiveHistoryEvent(t *testing.T, f *presenceFixture, machineID, streamID string, event *linkv1.Event) {
	t.Helper()
	result, err := f.state.ApplyEvent(t.Context(), machineID, streamID, event)
	if err != nil || !result.Applied || result.Mark != event.GetNumber() {
		t.Fatal("The history event and its covered settlements did not commit.")
	}
}

var sprintFiveHistoryRefreshRefs = []store.ChangeRef{
	{Topic: "agents", Key: "!refresh", Change: store.Saved},
	{Topic: "agent_thread", Key: "!refresh", Change: store.Saved},
	{Topic: "harness_choices", Key: "!refresh", Change: store.Saved},
	{Topic: "projects", Key: "refresh", Change: store.Saved},
	{Topic: "repositories", Key: "refresh", Change: store.Saved},
}

// This callback models an owner and its nested calls publishing within the supplied write.
func publishSprintFiveHistoryEffect(ctx context.Context, tx *store.Tx, settlement Settlement) error {
	for _, ref := range sprintFiveHistoryRefreshRefs {
		if UseFeedRefresh(ctx) {
			if err := tx.RecordOnce(ref); err != nil {
				return err
			}
		} else {
			ref.Key = settlement.Command.GetId()
			if err := tx.Record(ref); err != nil {
				return err
			}
		}
	}
	return nil
}

func seedSprintFiveCoveredResults(t *testing.T, f *presenceFixture, machineID, streamID string, watermark uint64) []string {
	t.Helper()
	const count = 257
	// All cancellations name the same start and turn, with distinct command identifiers.
	cancel := sprintFiveActionCases()[2]
	cancel.result, cancel.outcome = linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, OutcomeDone
	ids := make([]string, 0, count)
	for range count {
		row := seedSprintFiveHistoryStage(t, f, machineID, streamID, cancel, watermark)
		ids = append(ids, row.id)
	}
	return ids
}

func TestSprintFiveCoveredResultsFeedBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		count int
	}{
		{"one covered result", 1},
		{"two covered results", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPresenceFixture(t, nil)
			m := f.machine(t, make([]byte, 32), "covered result threshold")
			f.approve(t, m.ID)
			outboxFixtureExec(t, f.obs, "CREATE TABLE fixture_history_report_policy (refresh boolean NOT NULL)")
			newSprintFiveHistoryAudit(t, f, PartHooks{
				ReportApplied: map[ReportKind]reportHook{
					ReportHarnessesFound: func(ctx context.Context, tx *store.Tx, _ string, _ *linkv1.Event) error {
						_, err := tx.Exec(ctx, "INSERT INTO fixture_history_report_policy VALUES ($1)", UseFeedRefresh(ctx))
						return err
					},
				},
			}, publishSprintFiveHistoryEffect)
			stream := f.admit(t, m.ID, 1)
			action := sprintFiveActionCases()[2]
			watermark := uint64(1)
			rows := make([]claimFixtureRow, 0, tc.count)
			for range tc.count {
				rows = append(rows, seedSprintFiveHistoryStage(t, f, m.ID, stream.ID, action, watermark))
			}
			head := f.head(t)
			applySprintFiveHistoryEvent(t, f, m.ID, stream.ID, harnessEvent(watermark))
			if got := storetest.Scalar[bool](t, f.obs, "SELECT refresh FROM fixture_history_report_policy"); got != (tc.count == 2) {
				t.Error("The report owner did not receive the applicable publication policy before settlement.")
			}
			for _, row := range rows {
				requireSprintFiveHistoryEffect(t, f, m.ID, row.id,
					sprintFiveHistoryEffect{outcome: action.outcome, refresh: tc.count == 2, mark: watermark}, &watermark)
			}
			key := rows[0].id
			if tc.count == 2 {
				key = "!refresh"
			}
			if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=1 AND
				COALESCE(bool_and(scope='' AND key=$2 AND change='saved'), false)
				FROM feed WHERE position>$1 AND topic='agent_thread'`, head, key) {
				t.Error("The thread feed did not switch from itemized publication at one result to refresh at two.")
			}
		})
	}

	t.Run("covered backlog", func(t *testing.T) {
		t.Parallel()
		f := newPresenceFixture(t, nil)
		m := f.machine(t, make([]byte, 32), "covered result backlog")
		f.approve(t, m.ID)
		outboxFixtureExec(t, f.obs, "CREATE TABLE fixture_history_active_turn (agent_id text, start_id text, turn bigint)")
		active := sprintFiveActionCases()[2].action.GetCancelTurn()
		outboxFixtureExec(t, f.obs, "INSERT INTO fixture_history_active_turn VALUES ($1, $2, $3)",
			active.GetAgentId(), active.GetStartId(), int64(active.GetTurn()))
		newSprintFiveHistoryAudit(t, f, PartHooks{}, func(ctx context.Context, tx *store.Tx, event Settlement) error {
			cancel := event.Command.GetCancelTurn()
			var matches bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM fixture_history_active_turn
				WHERE agent_id=$1 AND start_id=$2 AND turn=$3)`, cancel.GetAgentId(), cancel.GetStartId(), int64(cancel.GetTurn())).Scan(&matches); err != nil {
				return err
			}
			if !matches {
				return store.NewDomainError("The cancellation did not name the fixture's active turn.")
			}
			return publishSprintFiveHistoryEffect(ctx, tx, event)
		})
		stream := f.admit(t, m.ID, 1)
		ids := seedSprintFiveCoveredResults(t, f, m.ID, stream.ID, 1)
		head := f.head(t)
		applySprintFiveHistoryEvent(t, f, m.ID, stream.ID, factsEvent(1, "Facts covering the backlog"))

		if eventMark(t, f, m.ID) != 1 || !storetest.Scalar[bool](t, f.obs, `SELECT count(*) = $2
			FROM link_commands c JOIN fixture_history_effects e ON c.id = e.command_id
			WHERE c.machine_id=$1 AND c.outcome='done' AND c.finished_at IS NOT NULL AND c.payload IS NULL
			  AND c.staged_event_number IS NULL AND c.staged_outcome IS NULL
			  AND e.outcome='done' AND e.watermark=1 AND e.event_mark=1 AND e.refresh AND NOT e.deferred`, m.ID, len(ids)) {
			t.Error("The mark, durable effects and actual outcomes did not commit together for every covered result.")
		}
		if got := storetest.Rows[string](t, f.obs, "SELECT command_id FROM fixture_history_effects ORDER BY ordinal"); !slices.Equal(got, ids) {
			t.Error("Covered results did not reach the owner in original queue order.")
		}
		for _, ref := range sprintFiveHistoryRefreshRefs {
			if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=1 AND
				COALESCE(bool_and(scope='' AND key=$3 AND change='saved'), false)
				FROM feed WHERE position>$1 AND topic=$2`, head, ref.Topic, ref.Key) {
				t.Errorf("The %s topic did not publish exactly one global saved refresh.", ref.Topic)
			}
		}
		if count := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM feed WHERE position>$1", head); count > 7 ||
			!storetest.Scalar[bool](t, f.obs, `SELECT count(*)=1 FROM feed
				WHERE position>$1 AND topic='machines' AND scope='' AND key=$2 AND change='saved'`, head, m.ID) {
			t.Error("The applying write did not publish one machine touch within its seven-reference budget.")
		}
		head = f.head(t)
		result, err := f.state.ApplyEvent(t.Context(), m.ID, stream.ID, factsEvent(1, "Repeated retained facts"))
		if err != nil || result.Applied || result.Mark != 1 || f.head(t) != head {
			t.Error("Replay of the covered event repeated its write or lost the mark.")
		}
	})

	t.Run("run promotion", func(t *testing.T) {
		t.Parallel()
		f := newPresenceFixture(t, nil)
		m := f.machine(t, make([]byte, 32), "promotion publication")
		f.approve(t, m.ID)
		outboxFixtureExec(t, f.obs, "CREATE TABLE fixture_history_lifecycle (kind text PRIMARY KEY, refresh boolean NOT NULL)")
		record := func(ctx context.Context, tx *store.Tx, kind string) error {
			_, err := tx.Exec(ctx, "INSERT INTO fixture_history_lifecycle VALUES ($1, $2)", kind, UseFeedRefresh(ctx))
			return err
		}
		newSprintFiveHistoryAudit(t, f, PartHooks{
			StreamAdmitted: func(ctx context.Context, tx *store.Tx, _ Admission) error { return record(ctx, tx, "admission") },
			RunChanged:     func(ctx context.Context, tx *store.Tx, _ RunChange) error { return record(ctx, tx, "promotion") },
			ReportApplied: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
				ReportHarnessesFound: func(ctx context.Context, tx *store.Tx, _ string, _ *linkv1.Event) error {
					return record(ctx, tx, "report")
				},
			},
		}, nil)
		run := fixtureStreamID(t)
		stream, err := f.state.BecomeCurrent(t.Context(), m.ID, fixtureStreamID(t), presenceAddress,
			RunAnnouncement{ID: run, FirstEventNumber: 2, LastEventNumber: 1})
		if err != nil || stream.Mark != 0 {
			t.Fatal("The pending run could not be admitted below its replay boundary.")
		}
		applySprintFiveHistoryEvent(t, f, m.ID, stream.ID, harnessEvent(1))
		if !storetest.Scalar[bool](t, f.obs, "SELECT count(*)=3 AND bool_and(refresh) FROM fixture_history_lifecycle") {
			t.Error("Admission and the promoting event did not select refresh before their lifecycle and report callbacks.")
		}
	})
}
