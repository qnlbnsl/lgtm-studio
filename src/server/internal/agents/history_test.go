package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestAgentHistoryCutoff(t *testing.T) {
	t.Parallel()
	t.Run("OrderedEffectsAndRestart", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		lead := f.lead(t, machine, "working", true)
		promptHistory := webv1.ThreadNoteKind_THREAD_NOTE_KIND_HISTORY_RESTORED
		cancelOrdinary := webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED
		cancelHistory := webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED
		results := historyNoteSettlements(t, lead)
		results = append(results,
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeTimedOut, 1),
			agentSettlement(t, lead, link.CommandPrompt, link.OutcomeDone, 1),
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeDone, 1),
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeHistoryRestored, 1),
			agentSettlement(t, lead, link.CommandPrompt, link.OutcomeHistoryRestored, 1),
		)
		before := f.snapshot(t, lead)
		saveRepairSettlementsDouble(t, f, machine, results)
		repeated := results[0]
		repeated.DeferForAgentStarts = true
		settleAgentDouble(t, f, repeated)
		f.requireSnapshot(t, lead, before)
		requireDeferredRows(t, f, machine, len(results))
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_deferred_settlements WHERE machine_id = $1 AND command_id = $2
    AND agent_id = $3 AND start_id = $4 AND turn = 1 AND kind = 'cancel_turn' AND outcome = 'history_restored')
`, machine, repeated.Command.GetId(), lead.agent, lead.start) {
			t.Error("Deferred storage lost the command's exact target or its original outcome.")
		}

		reopened := reopenedSettlementService(t, f)
		rollback := store.NewDomainError("The cutoff fixture rolled back the applying write.")
		consumedInside := -1
		err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			if err := reopened.applyDeferredSettlements(ctx, tx, machine); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM agent_deferred_settlements WHERE machine_id = $1`, machine).
				Scan(&consumedInside); err != nil {
				return err
			}
			return rollback
		})
		if err != rollback {
			t.Fatal("The cutoff transaction did not reach its injected rollback.")
		}
		if consumedInside != 0 {
			t.Error("The applying write did not consume its deferred rows before rollback.")
		}
		f.requireSnapshot(t, lead, before)
		requireDeferredRows(t, f, machine, len(results))

		applyHistoryCutoff(t, f, reopened, machine)
		requireSettlementNotes(t, f, lead, 1, 1, promptHistory, cancelOrdinary, cancelHistory)
		f.requireCheckout(t, lead, true, nil)
		requireDeferredRows(t, f, machine, 0)
		after := f.snapshot(t, lead)
		applyHistoryCutoff(t, f, reopened, machine)
		f.requireSnapshot(t, lead, after)
		for _, result := range results {
			requireSettlementLedger(t, f, result)
		}
	})

	t.Run("AlreadyRecordedCancellation", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		lead := f.lead(t, machine, "working", true)
		result := agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeFailed, 1)
		settleAgentDouble(t, f, result)
		before := f.snapshot(t, lead)
		results := []link.Settlement{
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeExpired, 1),
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeHistoryRestored, 1),
		}
		saveRepairSettlementsDouble(t, f, machine, results)
		f.requireSnapshot(t, lead, before)
		applyHistoryCutoff(t, f, f.service, machine)
		requireSettlementNotes(t, f, lead, 1, 1,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED)
		after := f.snapshot(t, lead)
		settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeTimedOut, 1))
		f.requireSnapshot(t, lead, after)
		requireDeferredRows(t, f, machine, 0)
	})

	t.Run("CoveredStartAndRepairReasons", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		ordinary := f.lead(t, machine, "starting", true)
		settleAgentDouble(t, f, agentSettlement(t, ordinary, link.CommandStartAgent, link.OutcomeDone, 0))
		f.requireLead(t, ordinary, "failed", "", 0, "other", true, true, 2)
		ordinaryBefore := f.snapshot(t, ordinary)
		cases := []struct {
			outcome link.SettlementOutcome
			reason  string
		}{
			{link.OutcomeDone, "history_restored"},
			{link.OutcomeHistoryRestored, "history_restored"},
			{link.OutcomeFailed, "other"},
			{link.OutcomeUnsupported, "start_not_delivered"},
			{link.OutcomeInterrupted, "start_interrupted"},
			{link.OutcomeTimedOut, "start_timed_out"},
		}
		for _, tc := range cases {
			t.Run(string(tc.outcome), func(t *testing.T) {
				// Serial. The cases share the agent fixture and its state.
				lead := f.lead(t, machine, "starting", true)
				result := agentSettlement(t, lead, link.CommandStartAgent, tc.outcome, 0)
				before := f.snapshot(t, lead)
				saveRepairSettlementsDouble(t, f, machine, []link.Settlement{result})
				f.requireSnapshot(t, lead, before)
				requireDeferredRows(t, f, machine, 1)
				applyHistoryCutoff(t, f, f.service, machine)
				f.requireLead(t, lead, "failed", "", 0, tc.reason, true, true, 2)
				f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
				f.requireCheckout(t, lead, true, nil)
				requireSettlementIntent(t, f, lead, true)
				requireSettlementLedger(t, f, result)
				requireDeferredRows(t, f, machine, 0)
			})
		}
		// Other start failures can publish feed entries, so compare the ordinary lead's rows.
		if f.snapshot(t, ordinary).rows != ordinaryBefore.rows {
			t.Error("Applying repair changed the ordinary covered start.")
		}
	})

	t.Run("DoneRequiresTerminalEvidence", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		waiting := f.lead(t, machine, "working", true)
		ended := f.lead(t, machine, "working", true)
		started := f.lead(t, machine, "starting", true)
		results := []link.Settlement{
			agentSettlement(t, waiting, link.CommandPrompt, link.OutcomeDone, 1),
			agentSettlement(t, waiting, link.CommandCancelTurn, link.OutcomeDone, 1),
			agentSettlement(t, ended, link.CommandPrompt, link.OutcomeDone, 1),
			agentSettlement(t, ended, link.CommandCancelTurn, link.OutcomeHistoryRestored, 1),
			agentSettlement(t, started, link.CommandStartAgent, link.OutcomeDone, 0),
		}
		saveRepairSettlementsDouble(t, f, machine, results)
		f.turnEnd(t, ended, ended.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		run := recordsID(t)
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, machine, started.started(run))
		})
		waitingBefore, endedBefore, startedBefore := f.snapshot(t, waiting), f.snapshot(t, ended), f.snapshot(t, started)
		requireDeferredRows(t, f, machine, len(results))
		applyHistoryCutoff(t, f, f.service, machine)
		f.requireSnapshot(t, waiting, waitingBefore)
		f.requireSnapshot(t, ended, endedBefore)
		f.requireSnapshot(t, started, startedBefore)
		requireDeferredRows(t, f, machine, 0)
		for _, result := range results {
			requireSettlementLedger(t, f, result)
		}
	})

	t.Run("OrdinaryPromptFailureBeforeCancellation", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		lead := f.lead(t, machine, "working", true)
		// The active turn is above 1, so a deferred note with a constant turn fails (issue 1763).
		settlementLaterTurnDouble(t, f, lead, lead.run, 3)
		// The unresolved and failed prompt outcomes are tested separately. Here use
		// the known failure and both kinds of cancellation for this exact turn.
		results := []link.Settlement{
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeHistoryRestored, 3),
			agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeFailed, 3),
			agentSettlement(t, lead, link.CommandPrompt, link.OutcomeExpired, 3),
		}
		saveRepairSettlementsDouble(t, f, machine, results)
		applyHistoryCutoff(t, f, f.service, machine)
		f.requireLead(t, lead, "idle", lead.run, 0, "", false, true, 4)
		f.requireNote(t, lead, 4, 3, 4, webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED)
		requireDeferredRows(t, f, machine, 0)
		for _, result := range results {
			requireSettlementLedger(t, f, result)
		}
	})

	t.Run("ExactTurnAndMachine", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine, otherMachine := f.machine(t), f.machine(t)
		lead := f.lead(t, machine, "working", true)
		other := f.lead(t, otherMachine, "working", true)
		stale := lead
		stale.start = recordsID(t)
		results := []link.Settlement{
			agentSettlement(t, lead, link.CommandPrompt, link.OutcomeHistoryRestored, 1),
			agentSettlement(t, stale, link.CommandCancelTurn, link.OutcomeHistoryRestored, 2),
		}
		saveRepairSettlementsDouble(t, f, machine, results)
		saveRepairSettlementsDouble(t, f, otherMachine, historyNoteSettlements(t, other))
		settlementLaterTurnDouble(t, f, lead, lead.run, 2)
		before, otherBefore := f.snapshot(t, lead), f.snapshot(t, other)
		applyHistoryCutoff(t, f, f.service, machine)
		f.requireSnapshot(t, lead, before)
		f.requireSnapshot(t, other, otherBefore)
		requireDeferredRows(t, f, machine, 0)
		requireDeferredRows(t, f, otherMachine, 3)
	})
}

func TestAgentHistoryFanout(t *testing.T) {
	t.Parallel()
	f := newSettlementFixture(t)
	machine := f.machine(t)
	var leads []reportLead
	var results []link.Settlement
	for range 64 {
		lead := f.lead(t, machine, "working", true)
		leads = append(leads, lead)
		results = append(results, historyNoteSettlements(t, lead)...)
	}
	saveRepairSettlementsDouble(t, f, machine, results)
	requireDeferredRows(t, f, machine, 64*3)
	reopened := reopenedSettlementService(t, f)
	var cutoffCalled, marked bool
	state, streamID := settlementLink(t, f, machine, recordsID(t), link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportFolderSeen: func(ctx context.Context, tx *store.Tx, id string, _ *linkv1.Event) error {
				// This carrier replaces the inventory callback of Agents item 6.
				// Link item 4 supplies the private refresh marker on this applying write.
				cutoffCalled, marked = true, link.UseFeedRefresh(ctx)
				return reopened.applyDeferredSettlements(ctx, tx, id)
			},
		},
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandCancelTurn: historyFanoutCancelSettlementStub,
		},
	})
	// Link item 4 selects bounded publication when two results are covered
	// together. These controls use the stub so the cutoff applies the notices.
	for i := range 2 {
		stageSettlementResult(t, f, state, streamID, agentSettlement(t, leads[i], link.CommandCancelTurn, link.OutcomeFailed, 1), 1)
	}

	head := recordsFeedHead(t, f.observer)
	requireSettlementEvent(t, state, machine, streamID, leads[0].reportCarrier(1), true)
	if !cutoffCalled {
		t.Error("The applying write did not invoke the cutoff fixture.")
	}
	if !marked {
		t.Error("The applying write did not supply the Link refresh marker.")
	}
	f.requireAgentReferences(t, head, "agent_thread//!refresh")
	requireSettlementFeedBound(t, f, head)
	for _, lead := range leads {
		requireSettlementNotes(t, f, lead, 1, 1,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_HISTORY_RESTORED,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED)
	}
	requireDeferredRows(t, f, machine, 0)
	for _, result := range results {
		requireSettlementLedger(t, f, result)
	}
}

// historyFanoutCancelSettlementStub is the test writer's owner for the staged results.
func historyFanoutCancelSettlementStub(context.Context, *store.Tx, link.Settlement) error {
	return nil
}

func historyNoteSettlements(t *testing.T, lead reportLead) []link.Settlement {
	t.Helper()
	// Seed the desired notices in reverse of application order.
	return []link.Settlement{
		agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeHistoryRestored, 1),
		agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeFailed, 1),
		agentSettlement(t, lead, link.CommandPrompt, link.OutcomeHistoryRestored, 1),
	}
}

// saveRepairSettlementsDouble supplies the terminal ledger write and defer flag
// that Link item 4 will provide before calling SettleCommand during repair.
func saveRepairSettlementsDouble(t *testing.T, f *leadReportsFixture, machine string, results []link.Settlement) {
	t.Helper()
	stream := recordsID(t)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		for _, settlement := range results {
			var action link.CommandKind
			switch settlement.Command.GetAction().(type) {
			case *linkv1.Command_StartAgent:
				action = link.CommandStartAgent
			case *linkv1.Command_Prompt:
				action = link.CommandPrompt
			case *linkv1.Command_CancelTurn:
				action = link.CommandCancelTurn
			}
			_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, created_at, expires_at, sent_stream_id,
    handoff_started, dispatched, outcome, finished_at)
VALUES ($1, $2, $3, transaction_timestamp(), transaction_timestamp() + interval '2 minutes', $4,
    true, true, $5, transaction_timestamp())`, settlement.Command.GetId(), machine, action, stream, settlement.Outcome)
			if err != nil {
				return err
			}
			settlement.DeferForAgentStarts = true
			if err := f.service.SettleCommand(ctx, tx, settlement); err != nil {
				return err
			}
		}
		return nil
	})
}

func applyHistoryCutoff(t *testing.T, f *leadReportsFixture, service *Service, machine string) {
	t.Helper()
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return service.applyDeferredSettlements(ctx, tx, machine)
	})
}

func reopenedSettlementService(t *testing.T, f *leadReportsFixture) *Service {
	t.Helper()
	return NewService(openRecordsStore(t, f.config), nil, f.registry, f.service.commands, f.projects, nil, t.Context())
}

func requireDeferredRows(t *testing.T, f *leadReportsFixture, machine string, want int) {
	t.Helper()
	if got := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_deferred_settlements WHERE machine_id = $1", machine); got != want {
		t.Errorf("There are %d deferred rows, want %d.", got, want)
	}
}
