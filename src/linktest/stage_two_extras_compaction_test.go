package linktest

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestStageTwoExtrasCompaction runs the paired checks E4 and E5 of the extras of a conversation
// (docs/specs/2026-12-02-conversation-extras-design.md, "Paired checks"). Each case starts a
// server, a client and the stand-in, and waits for no limit of the product. The two cases run
// side by side, and each takes about 10 to 20 seconds on a loaded host.
func TestStageTwoExtrasCompaction(t *testing.T) {
	t.Parallel()
	t.Run("E4ByHand", parallel(testStageTwoCompactByHand))
	t.Run("E5ByTheHarness", parallel(testStageTwoCompactByHarness))
}

// E4. The owner compacts an idle lead. The thread shows the note that a compaction was requested,
// which begins the turn, and the lead works. The stand-in receives /compact as a prompt, reports
// the compaction in progress and then completed twice, then a smaller context. The thread holds
// one note that the conversation was compacted, without the summary, the turn ends once, and the
// stored reading drops. A compaction of the working lead is refused. A compaction that the
// configuration does not script runs the stand-in's own /compact.
func testStageTwoCompactByHand(t *testing.T) {
	const goal = "stage two extras compaction goal"
	f := newStageTwoExtrasFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id, start)
		config.Turns = [][]sprintSevenAction{
			{stageTwoUsage(120000, 200000), sevenText("the goal is read")},
			{
				stageTwoCompaction("by-hand", "in_progress"), sevenMark("compacting"), sevenWait("compact-go"),
				stageTwoCompaction("by-hand", "completed"), stageTwoCompaction("by-hand", "completed"),
				stageTwoUsage(30000, 200000),
			},
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.log.wait(t, sprintSixWait, "the lead's first reading", lead, func(agent *webv1.Agent) bool {
		return stageTwoIdle(agent) && stageTwoReading(120000, 200000)(agent)
	})

	turn, err := f.compact(t, lead)
	if err != nil || turn == 0 {
		t.Fatalf("The compaction of the idle lead was refused (%s: %v).", connect.CodeOf(err), err)
	}
	items := f.waitThread(t, lead, "the note that a compaction was requested", func(items []*webv1.ThreadItem) bool {
		return len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_REQUESTED)) == 1
	})
	if requested := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_REQUESTED)[0]; requested.GetNumber() != turn || requested.GetTurn() != turn {
		t.Fatalf("The note of the request is item %d of turn %d, want the item that begins turn %d.", requested.GetNumber(), requested.GetTurn(), turn)
	}
	f.waitMarker(t, leadStart, "compacting")
	f.log.wait(t, sprintSixWait, "the lead to work on the compaction", lead, func(agent *webv1.Agent) bool {
		return lifecycleWorking(agent) && agent.GetActiveTurn() == turn
	})
	if prompt := stageTwoPrompt(t, f.journal(t, leadStart), "/compact"); prompt < 0 {
		t.Fatal("The stand-in did not receive /compact as a prompt.")
	}
	_, err = f.compact(t, lead)
	requireItemSevenRefusal(t, err, connect.CodeFailedPrecondition, stageTwoAnswering, "The compaction of a working lead")

	f.release(t, leadStart, "compact-go")
	ended := stageTwoTurnEnd(t, f, lead, turn)
	if !stageTwoReading(30000, 200000)(ended) {
		t.Fatalf("The compacted lead holds the reading %v, want 30,000 of 200,000 tokens.", ended.GetContext())
	}
	items = f.waitThread(t, lead, "the note that the conversation was compacted", func(items []*webv1.ThreadItem) bool {
		return len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)) > 0
	})
	compacted := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)
	if len(compacted) != 1 || compacted[0].GetTurn() != turn {
		t.Fatalf("The thread holds %d notes that the conversation was compacted, want one in turn %d.", len(compacted), turn)
	}
	for _, item := range items {
		if strings.Contains(item.GetText(), stageTwoCompactSummary) {
			t.Fatal("The thread shows the compaction's summary.")
		}
	}
	if count := f.turnsEnded(lead, turn); count != 1 {
		t.Fatalf("The compaction's turn ended %d times, want once.", count)
	}

	// An unscripted compaction runs the stand-in's own /compact, which halves the context.
	again, err := f.compact(t, lead)
	if err != nil {
		t.Fatalf("The second compaction of the idle lead was refused (%s).", connect.CodeOf(err))
	}
	if ended := stageTwoTurnEnd(t, f, lead, again); !stageTwoReading(15000, 200000)(ended) {
		t.Fatalf("The second compaction left the reading %v, want 15,000 of 200,000 tokens.", ended.GetContext())
	}
	f.waitThread(t, lead, "the note of the second compaction", func(items []*webv1.ThreadItem) bool {
		notes := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)
		return len(notes) == 2 && notes[1].GetTurn() == again
	})
}

// E5. Inside an ordinary turn the stand-in compacts by itself. A completed compaction leaves the
// note that the conversation was compacted in that turn, and a failed one the note that the
// compaction failed. Each turn goes on after its note.
func testStageTwoCompactByHarness(t *testing.T) {
	const goal, long, failing = "stage two extras harness compaction goal", "stage two long turn", "stage two failing compaction"
	f := newStageTwoExtrasFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id, start)
		config.Turns = [][]sprintSevenAction{
			{sevenText("the goal is read")},
			{stageTwoCompaction("own", "in_progress"), stageTwoCompaction("own", "completed"), sevenText("the long turn goes on")},
			{stageTwoCompaction("own-failed", "in_progress"), stageTwoCompaction("own-failed", "failed"), sevenText("the turn goes on after the failure")},
		}
		return config
	}
	lead, _, _ := f.createLead(t, goal)
	f.idle(t, lead)

	reply, err := f.message(t, lead, long)
	if err != nil {
		t.Fatalf("The long message was refused (%s).", connect.CodeOf(err))
	}
	items := f.waitThread(t, lead, "the note of the harness's compaction", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetText() == "the long turn goes on" }) != nil &&
			len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)) > 0
	})
	if compacted := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED); len(compacted) != 1 || compacted[0].GetTurn() != reply.GetTurn() {
		t.Fatalf("The thread holds %d notes that the conversation was compacted, want one in turn %d.", len(compacted), reply.GetTurn())
	}
	stageTwoTurnEnd(t, f, lead, reply.GetTurn())

	reply, err = f.message(t, lead, failing)
	if err != nil {
		t.Fatalf("The message of the failing compaction was refused (%s).", connect.CodeOf(err))
	}
	items = f.waitThread(t, lead, "the note that the compaction failed", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetText() == "the turn goes on after the failure" }) != nil &&
			len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_FAILED)) > 0
	})
	if failed := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_FAILED); len(failed) != 1 || failed[0].GetTurn() != reply.GetTurn() {
		t.Fatalf("The thread holds %d notes that the compaction failed, want one in turn %d.", len(failed), reply.GetTurn())
	}
	if compacted := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED); len(compacted) != 1 {
		t.Fatal("A failed compaction added the note that the conversation was compacted.")
	}
}
