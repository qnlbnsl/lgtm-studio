package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func newKeptTranscript(t *testing.T) (*inventoryFixture, reportLead, *threadOutputFixture) {
	t.Helper()
	f := newInventoryFixture(t)
	machine, run := f.machine(t), recordsID(t)
	f.admitRun(t, machine, run)
	lead := f.boundLead(t, machine, "working", run)
	storetest.Exec(t, f.observer, "UPDATE thread_items SET start_id = $2 WHERE agent_id = $1 AND number = 1", lead.agent, lead.start)
	return f, lead, &threadOutputFixture{f.leadRecordsFixture, machine, lead.agent, lead.start, run}
}

func TestKeptStartContinuesTranscript(t *testing.T) {
	t.Parallel()
	f, lead, thread := newKeptTranscript(t)
	machine, newRun := lead.machine, recordsID(t)
	text, tool := recordsID(t), recordsID(t)
	thread.apply(t, machine, textOutput(text, 0, "First"))
	thread.apply(t, machine, toolOutput(tool, "Check", 1, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS))
	thread.apply(t, machine, toolOutputChunk(tool, 0, "one"))
	thread.requireText(t, 2, 2, "First")
	thread.requireTool(t, 3, 4, 1, "Check", linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS)

	f.admitRun(t, machine, newRun)
	requireRecordsWrite(t, f.applyStarts(t, f.service, machine, keptHeld(lead, newRun, true)), "The keeper adoption failed.")
	before := thread.state(t)
	thread.apply(t, machine, textOutput(text, 5, " stale"))
	thread.apply(t, machine, textOutput(recordsID(t), 0, "Stale item"))
	thread.requireUnchanged(t, before)

	// The keeper may replay the last pieces and the new reports under the new run.
	thread.runID = newRun
	thread.apply(t, machine, textOutput(text, 0, "First"))
	thread.apply(t, machine, toolOutputChunk(tool, 0, "one"))
	thread.requireUnchanged(t, before)
	finish := func() {
		thread.apply(t, machine, textOutput(text, 5, " part"))
		thread.apply(t, machine, toolOutputChunk(tool, 3, " two"))
		thread.apply(t, machine, toolOutput(tool, "Check", 2, linkv1.ToolStatus_TOOL_STATUS_COMPLETED))
	}
	finish()
	thread.requireText(t, 2, 5, "First part")
	thread.requireTool(t, 3, 7, 2, "Check", linkv1.ToolStatus_TOOL_STATUS_COMPLETED)
	if got := readSavedToolOutput(t, thread, 3).GetText(); got != "one two" {
		t.Fatalf("After adoption the tool output was %q, want %q.", got, "one two")
	}
	after := thread.state(t)
	finish()
	thread.requireUnchanged(t, after)
	thread.requireThreadKeys(t, before.feed, "2/5", "3/6", "3/7")
}

func TestKeptStartLeavesReplacedTranscriptAlone(t *testing.T) {
	t.Parallel()
	f, lead, thread := newKeptTranscript(t)
	item := recordsID(t)
	thread.apply(t, lead.machine, textOutput(item, 0, "Original"))

	// The same runner started a replacement before it restarted.
	replacement := lead
	replacement.start = recordsID(t)
	storetest.Exec(t, f.observer, "UPDATE agents SET start_id = $2 WHERE id = $1", lead.agent, replacement.start)
	current := *thread
	current.startID = replacement.start
	turn := openLaterOutputTurnDouble(t, &current)
	current.runID = recordsID(t)
	f.admitRun(t, lead.machine, current.runID)
	requireRecordsWrite(t, f.applyStarts(t, f.service, lead.machine, keptHeld(replacement, current.runID, true)), "The replacement adoption failed.")

	if got := storetest.Scalar[string](t, f.observer, `
SELECT run_id FROM thread_output_items WHERE agent_id = $1 AND item_id = $2`, lead.agent, item); got != lead.run {
		t.Fatal("Adopting the replacement changed the original start's output binding.")
	}
	before := thread.state(t)
	thread.apply(t, lead.machine, textOutput(item, 8, " stale"))
	reused := textOutput(item, 8, " replacement")
	reused.Turn = uint64(turn)
	current.apply(t, lead.machine, reused)
	thread.requireUnchanged(t, before)
	thread.requireText(t, 2, 2, "Original")
}
