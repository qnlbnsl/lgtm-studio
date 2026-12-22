package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestTranscriptRecoveryFencesFormerWriter(t *testing.T) {
	t.Parallel()
	t.Run("released", func(t *testing.T) {
		t.Parallel()
		checkTranscriptRecovery(t, "stopped")
	})
	t.Run("disconnected", func(t *testing.T) {
		t.Parallel()
		checkTranscriptRecovery(t, "working")
	})
}

func checkTranscriptRecovery(t *testing.T, state string) {
	t.Helper()
	f := newLeadReportsFixture(t)
	source := f.lead(t, f.machine(t), state, state == "working")
	thread := &threadOutputFixture{f.leadRecordsFixture, source.machine, source.agent, source.start, source.run}
	destination := f.lead(t, thread.secondMachine(t), "starting", true)
	account, backup := recordsID(t), recordsID(t)
	storetest.Exec(t, f.observer, `UPDATE agents SET sign_in_id=$1,sign_in_revision=1`, account)
	storetest.Exec(t, f.observer, `UPDATE thread_items SET start_id=$1 WHERE agent_id=$2 AND number=1`, source.start, source.agent)
	storetest.Exec(t, f.observer, `INSERT INTO native_session_backups
        (id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext)
        VALUES ($1,$2,'scripted-session','claude',$3,'example',$4,'example')`, backup, source.agent, account, make([]byte, 32))
	storetest.Exec(t, f.observer, `INSERT INTO native_session_heads VALUES ($1,$2)`, source.agent, backup)

	item := recordsID(t)
	thread.apply(t, source.machine, textOutput(item, 0, "First"))
	thread.requireText(t, 2, 2, "First")
	f.apply(t, destination.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, source.machine); err != nil {
			return err
		}
		var disconnectedStart string
		if state == "working" {
			disconnectedStart = source.start
		}
		_, err := sessionrecovery.ClaimSelected(ctx, tx, source.agent, source.repository, account, "claude", destination.agent, backup, disconnectedStart, f.service)
		return err
	})

	// The source still has its original start and run. Neither a continuation nor
	// a new item from that same producer can change the conversation after recovery.
	before := thread.state(t)
	thread.apply(t, source.machine, textOutput(item, 5, " late"))
	thread.apply(t, source.machine, textOutput(recordsID(t), 0, "Another answer"))
	thread.apply(t, source.machine, toolOutput(recordsID(t), "Tool", 1, linkv1.ToolStatus_TOOL_STATUS_COMPLETED))
	f.apply(t, source.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyContextObserved(ctx, tx, source.machine, &linkv1.Event{
			Number: 1, Report: &linkv1.Event_ContextObserved{ContextObserved: &linkv1.ContextObserved{
				AgentId: source.agent, StartId: source.start, RunId: source.run, UsedTokens: 100, WindowTokens: 1000,
			}},
		})
	})
	thread.requireUnchanged(t, before)
	thread.requireText(t, 2, 2, "First")

	// Cleanup of an unsuccessful launch releases the reservation.
	storetest.Exec(t, f.observer, `UPDATE agents SET state='failed',failure_before_start=true,
        failure_reason='session_missing',holds_folder=false WHERE id=$1`, destination.agent)
	thread.apply(t, source.machine, textOutput(item, 5, " again"))
	thread.requireText(t, 2, before.revision+1, "First again")
}

func TestTranscriptClosedWriterAndOldTurn(t *testing.T) {
	t.Parallel()
	f := newTerminalTranscriptFixture(t)
	storetest.Exec(t, f.observer, `UPDATE agents SET start_mode=$2, writer_closed=true,
        state='idle', active_turn=NULL, holds_folder=false WHERE id=$1`, f.agentID, modeInteractive)
	before := f.state(t)
	f.apply(t, f.machine, textOutput(recordsID(t), 0, "Closed writer"))
	terminalID, mode := recordsID(t), "plan"
	for _, report := range []*linkv1.ThreadOutput{
		{TerminalTurnId: &terminalID, Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "Late prompt"}},
		{ObservedModeId: &mode, Part: &linkv1.ThreadOutput_InteractiveProgress{InteractiveProgress: true}},
		{Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
			Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED}}},
	} {
		report.AgentId, report.StartId, report.RunId, report.ItemId = f.agentID, f.startID, f.runID, recordsID(t)
		requireRecordsWrite(t, f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyThreadOutput(ctx, tx, f.machine, report)
		}), "The terminal report could not be applied.")
	}
	f.requireUnchanged(t, before)

	// A delayed mode report from an ended turn must not replace the idle setting.
	storetest.Exec(t, f.observer, `UPDATE agents SET writer_closed=false, holds_folder=true WHERE id=$1`, f.agentID)
	f.apply(t, f.machine, &linkv1.ThreadOutput{ItemId: recordsID(t), Turn: 1, ObservedModeId: &mode,
		Part: &linkv1.ThreadOutput_InteractiveProgress{InteractiveProgress: true}})
	f.requireUnchanged(t, before)

	// An idle resume uses the existing turn counter. The new writer may not
	// attach a fresh output item to the former start's prompt.
	f.startID, f.runID = recordsID(t), recordsID(t)
	storetest.Exec(t, f.observer, `UPDATE agents SET start_id=$2, run_id=$3 WHERE id=$1`, f.agentID, f.startID, f.runID)
	f.apply(t, f.machine, textOutput(recordsID(t), 0, "Wrong start"))
	f.requireUnchanged(t, before)
}
