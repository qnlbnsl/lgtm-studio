package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestLateToolResultPreservesActiveTurnSilence(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	id := recordsID(t)
	f.apply(t, f.machine, toolOutput(id, "Check", 1, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS))
	active := openLaterOutputTurnDouble(t, f)
	before := f.state(t)
	wrong := toolOutput(id, "Wrong turn", 2, linkv1.ToolStatus_TOOL_STATUS_COMPLETED)
	wrong.Turn = uint64(active)
	f.apply(t, f.machine, wrong)
	f.requireUnchanged(t, before)

	// The previous turn can finish its original item while this turn stays silent.
	f.apply(t, f.machine, toolOutputChunk(id, 0, "late output"))
	f.apply(t, f.machine, toolOutput(id, "Check", 2, linkv1.ToolStatus_TOOL_STATUS_FAILED))
	f.requireTool(t, 2, before.revision+2, 2, "Check", linkv1.ToolStatus_TOOL_STATUS_FAILED)
	if got := readSavedToolOutput(t, f, 2).GetText(); got != "late output" {
		t.Fatal("The late output was lost.")
	}
	after := f.state(t)
	f.apply(t, f.machine, toolOutput(id, "Stale progress", 3, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS))
	f.apply(t, f.machine, toolOutput(id, "Stale completion", 4, linkv1.ToolStatus_TOOL_STATUS_COMPLETED))
	f.requireUnchanged(t, after)
	if !after.lastOutput.Equal(*before.lastOutput) {
		t.Fatal("A result from an older turn postponed the current turn's stall check.")
	}
	assertOutputLeadState(t, f, "working", &active, before.barrier, true)
	current := toolOutput(recordsID(t), "Next", 1, linkv1.ToolStatus_TOOL_STATUS_PENDING)
	current.Turn = uint64(active)
	at := f.apply(t, f.machine, current)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM thread_output_items
    WHERE agent_id = $1 AND item_id = $2 AND start_id = $3 AND turn = $4 AND kind = 'tools'
)`, f.agentID, current.ItemId, f.startID, active) {
		t.Fatal("The current tool was not stored on the active turn of its start.")
	}
	if last := f.state(t).lastOutput; last == nil || !at.contains(*last) {
		t.Fatal("The current tool did not refresh the silence timer.")
	}
}

func TestStallWatchRespectsOpenAndRecentlyClosedQuestions(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	var closed time.Time
	open := true
	f.service.RegisterRequestHooks(RequestHooks{Waiting: func(_ context.Context, _ *store.Tx, id string, since time.Time) (bool, error) {
		return id == worker.agent && (open || closed.After(since)), nil
	}})
	f.sweepAt(t, now.Add(11*time.Minute))
	f.sweepAt(t, now.Add(31*time.Minute))
	open, closed = false, now.Add(32*time.Minute)
	f.sweepAt(t, now.Add(36*time.Minute))
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_stalls WHERE agent_id=$1", worker.agent); n != 0 {
		t.Fatal("The wait was counted as silence.")
	}
	f.sweepAt(t, now.Add(43*time.Minute))
	f.sweepAt(t, now.Add(55*time.Minute))
	if !storetest.Scalar[bool](t, f.observer, "SELECT count(*)=1 AND bool_and(woken_at IS NULL AND told_at IS NOT NULL) FROM agent_stalls WHERE agent_id=$1", worker.agent) {
		t.Fatal("Expected one escalation without probing the worker.")
	}
}

func TestQueuedTurnSilenceStartsAtDispatch(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	f.send(t, lead, "Wait in the queue.", 2, 3)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE thread_items SET began_at = clock_timestamp() - interval '1 hour' WHERE agent_id = $1 AND number = 3", lead.agent)
		return err
	})
	before := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireMessage(t, lead, 3, 3, "owner", "sent")
	since := storetest.Scalar[time.Time](t, f.observer, "SELECT "+stallSince+" FROM agents a WHERE a.id = $1", lead.agent)
	if since.Before(before) {
		t.Fatal("Time in the queue counted as silence in a new turn.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		item, err := scanDetailedThreadItem(tx.QueryRow(ctx, "SELECT "+detailedThreadItemColumns+" FROM thread_items WHERE agent_id = $1 AND number = 3", lead.agent))
		if err != nil {
			return err
		}
		if !item.GetTurnOpenedAt().AsTime().Equal(since) || !item.GetBeganAt().AsTime().Before(before) {
			t.Error("The thread must distinguish the start of the turn from the original message time.")
		}
		return nil
	})
}
