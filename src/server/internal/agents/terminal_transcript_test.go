package agents

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// newTerminalTranscriptFixture is the thread output fixture on a database that also holds the
// link's tables, which the end of a turn reads.
func newTerminalTranscriptFixture(t *testing.T) *threadOutputFixture {
	t.Helper()
	base := newLeadReportsFixture(t).leadRecordsFixture
	machineID := base.machine(t)
	base.saveChoice(t, machineID)
	lead := recordsLead(t, machineID)
	start := recordsID(t)
	requireRecordsWrite(t, base.create(t, lead, initialRecordsGoal, start), "The fixture could not create the terminal lead.")
	f := &threadOutputFixture{base, machineID, lead.GetId(), start, recordsID(t)}
	bindOutputProducerDouble(t, f)
	return f
}

func TestTerminalTranscriptStorage(t *testing.T) {
	t.Parallel()
	f := newTerminalTranscriptFixture(t)
	write := func(op func(context.Context, *store.Tx) error) {
		t.Helper()
		err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return op(ctx, tx)
		})
		requireRecordsWrite(t, err, "The terminal transcript fixture could not write.")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET start_mode = $2, state = 'idle', active_turn = NULL WHERE id = $1", f.agentID, modeInteractive)
		return err
	})
	apply := func(report *linkv1.ThreadOutput) {
		t.Helper()
		report.AgentId, report.StartId, report.RunId = f.agentID, f.startID, f.runID
		write(func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyThreadOutput(ctx, tx, f.machine, report)
		})
	}

	const prompt = "The owner typed this in the terminal."
	terminalID, unknownID := recordsID(t), recordsID(t)
	open := &linkv1.ThreadOutput{ItemId: recordsID(t), TerminalTurnId: &terminalID,
		Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: prompt}}
	apply(open)

	turn := storetest.Scalar[int64](t, f.observer, "SELECT active_turn FROM agents WHERE id = $1", f.agentID)
	if turn != 2 || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND start_id = $2
    AND number = $3 AND turn = $3 AND terminal_turn_id = $4 AND text = $5 AND origin = 'owner' AND kind = 'user')
`, f.agentID, f.startID, turn, terminalID, prompt) {
		t.Fatalf("The terminal prompt did not open the owner's turn 2. Got %d.", turn)
	}
	opened := f.state(t)
	apply(proto.CloneOf(open))
	f.requireUnchanged(t, opened)

	unknown := textOutput(recordsID(t), 0, "This text has no open turn.")
	unknown.TerminalTurnId = &unknownID
	apply(unknown)
	f.requireUnchanged(t, opened)

	answer := textOutput(recordsID(t), 0, "The terminal's answer.")
	answer.TerminalTurnId = &terminalID
	apply(answer)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'agent' AND text = $3)
`, f.agentID, turn, answer.GetText().GetText()) {
		t.Fatal("Terminal output did not bind to the owner's turn.")
	}

	before := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET last_output_at = $2 WHERE id = $1", f.agentID, before)
		return err
	})
	progress := &linkv1.ThreadOutput{ItemId: recordsID(t), TerminalTurnId: &unknownID,
		Part: &linkv1.ThreadOutput_InteractiveProgress{InteractiveProgress: true}}
	apply(progress)
	progress.TerminalTurnId, progress.Turn = nil, 1
	apply(progress)
	if at := f.state(t).lastOutput; at == nil || !at.Equal(before) {
		t.Fatalf("Progress for another turn moved the active turn's clock. Got %v.", at)
	}
	progress.TerminalTurnId, progress.Turn = &terminalID, 0
	apply(progress)
	activeProgress := f.state(t).lastOutput
	if activeProgress == nil || !activeProgress.After(before) {
		t.Fatalf("Progress for the active terminal turn did not move its clock. Got %v.", activeProgress)
	}

	end := &linkv1.TurnEnded{AgentId: f.agentID, StartId: f.startID, RunId: f.runID,
		TerminalTurnId: &unknownID, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED}
	write(func(ctx context.Context, tx *store.Tx) error {
		resolved, err := ResolveTerminalTurnEnded(ctx, tx, f.machine, end)
		if err != nil {
			return err
		}
		if resolved != nil {
			t.Error("A turn end with an unknown identifier was resolved.")
		}
		end.TerminalTurnId = &terminalID
		resolved, err = ResolveTerminalTurnEnded(ctx, tx, f.machine, end)
		if err != nil {
			return err
		}
		if resolved.GetTurn() != uint64(turn) || resolved.GetTerminalTurnId() != "" || end.GetTurn() != 0 {
			t.Errorf("The turn end did not resolve to turn %d without changing the input. Got %v.", turn, resolved)
			return nil
		}
		return f.service.ApplyTurnEnded(ctx, tx, f.machine, resolved)
	})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'idle' AND active_turn IS NULL AND last_answer_turn = $2 FROM agents WHERE id = $1
`, f.agentID, turn) {
		t.Fatal("The turn end did not close the active turn and set the last answer.")
	}
	// The link may replay the opening after the turn's end. The identifier opens no second turn.
	ended := f.state(t)
	apply(proto.CloneOf(open))
	f.requireUnchanged(t, ended)

	// A model and an effort that the harness does not offer are observations: they are saved beside
	// the chosen values, which a start carries, and an interactive agent shows them.
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET model_id = 'first', effort_id = 'first-effort', run_mode = $2 WHERE id = $1",
			f.agentID, modeInteractive)
		return err
	})
	choices := func(model, effort, observedModel, observedEffort, shownModel, shownEffort string) {
		t.Helper()
		if !storetest.Scalar[bool](t, f.observer, `
SELECT model_id = $2 AND effort_id = $3 AND observed_model_id = $4 AND observed_effort_id = $5 FROM agents WHERE id = $1
`, f.agentID, model, effort, observedModel, observedEffort) {
			t.Fatalf("The agent does not hold the chosen %s and %s beside the observed %s and %s.", model, effort, observedModel, observedEffort)
		}
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", f.agentID))
		if err != nil {
			t.Fatal(err)
		}
		if record.GetModelId() != shownModel || record.GetEffortId() != shownEffort {
			t.Fatalf("The agent shows %s and %s, not %s and %s.", record.GetModelId(), record.GetEffortId(), shownModel, shownEffort)
		}
	}
	progress.TerminalTurnId = nil
	progress.ObservedModelId, progress.ObservedEffortId, progress.ObservedModeId =
		proto.String("fixture-model"), proto.String("high"), proto.String("plan")
	apply(progress)
	if !storetest.Scalar[bool](t, f.observer, "SELECT mode_id = $2 AND last_output_at = $3 FROM agents WHERE id = $1",
		f.agentID, progress.GetObservedModeId(), *activeProgress) {
		t.Fatal("Idle progress must save the observed mode without moving the clock.")
	}
	choices("first", "first-effort", "fixture-model", "high", "fixture-model", "high")

	// A model and an effort that the harness offers also become the chosen values.
	progress.ObservedModelId, progress.ObservedEffortId, progress.ObservedModeId = proto.String("second"), proto.String("second-effort"), nil
	apply(progress)
	choices("second", "second-effort", "second", "second-effort", "second", "second-effort")

	// A later model that is not offered leaves the adopted choice. The shown value follows the run
	// mode: an ACP agent shows its chosen values.
	progress.ObservedModelId, progress.ObservedEffortId = proto.String("fixture-model"), nil
	apply(progress)
	choices("second", "second-effort", "fixture-model", "second-effort", "fixture-model", "second-effort")
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET run_mode = $2 WHERE id = $1", f.agentID, modeACP)
		return err
	})
	choices("second", "second-effort", "fixture-model", "second-effort", "second", "second-effort")

	compact := &linkv1.ThreadOutput{ItemId: recordsID(t), Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
		Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED}}}
	apply(compact)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND turn = number AND turn > $2 AND kind = 'note' AND note_kind = $3)
`, f.agentID, turn, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)) {
		t.Fatal("The idle compaction did not get a thread item outside the last turn.")
	}
	compacted := f.state(t)
	apply(proto.CloneOf(compact))
	f.requireUnchanged(t, compacted)

	// A prompt that the server sent and that the program has not taken gives way to a turn that the
	// owner typed. It waits as a message with its command, and the keeper's report that it began
	// its turn makes that turn the running turn again.
	var booked int64
	write(func(ctx context.Context, tx *store.Tx) error {
		var revision int64
		if err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, last_turn = last_item_number + 1,
    active_turn = last_item_number + 1, state = 'working', thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_turn, thread_revision`, f.agentID).Scan(&booked, &revision); err != nil {
			return err
		}
		return insertMessageItem(ctx, tx, f.agentID, f.startID, booked, booked, revision,
			MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER}, "The server sent this prompt.")
	})
	secondID := recordsID(t)
	apply(&linkv1.ThreadOutput{ItemId: recordsID(t), TerminalTurnId: &secondID,
		Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "The owner typed first."}})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT a.active_turn = $2 + 1 AND EXISTS (
    SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id AND w.item = $2 AND w.dispatched)
FROM agents a WHERE a.id = $1`, f.agentID, booked) {
		t.Fatal("The owner's turn did not run before the waiting prompt of the server.")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		// A request of the owner's turn finds the turn's number by the same identifier.
		if got, err := ResolveTerminalTurn(ctx, tx, f.machine, f.agentID, f.startID, f.runID, secondID); err != nil || got != booked+1 {
			t.Errorf("The owner's turn resolved to %d (%v), want %d.", got, err, booked+1)
		}
		if got, err := ResolveTerminalTurn(ctx, tx, f.machine, f.agentID, f.startID, f.runID, unknownID); err != nil || got != 0 {
			t.Errorf("An unknown identifier resolved to turn %d (%v).", got, err)
		}
		resolved, err := ResolveTerminalTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{AgentId: f.agentID, StartId: f.startID,
			RunId: f.runID, TerminalTurnId: &secondID, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
		if err != nil {
			return err
		}
		if err := f.service.ApplyTurnEnded(ctx, tx, f.machine, resolved); err != nil {
			return err
		}
		return f.service.ApplyMessageDelivered(ctx, tx, f.machine, &linkv1.MessageDelivered{AgentId: f.agentID, StartId: f.startID,
			RunId: f.runID, Item: uint64(booked), Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN})
	})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'working' AND active_turn = $2
    AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1)
FROM agents WHERE id = $1`, f.agentID, booked) {
		t.Fatal("The waiting prompt did not begin its turn after the owner's turn.")
	}
}
