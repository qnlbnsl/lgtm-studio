package linktest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestInteractiveLeadReportsBothTerminalTurns checks rules 14, 15 and 19 of the interactive parity
// design of 2026-12-04 (item X1) on an agent that nobody holds. The owner saved Interactive for
// Claude Code, so the lead of a new project starts in the interactive mode, as rule 7 says. The
// keeper types the goal, and the answer reaches the thread from the program's transcript. The owner
// then types a prompt in the terminal page. That prompt is stored as the owner's message of a second
// turn, its answer follows in the same turn, and both turns have their usage. The stand-in writes
// the second answer after three seconds of thinking records, which are progress and wake no stall.
//
// The case starts a real client and server beside the stand-in, whose interactive part is
// testdata/stand-in/native.go with native_transcript.go.
func TestInteractiveLeadReportsBothTerminalTurns(t *testing.T) {
	t.Parallel()
	const goal = "The keeper types the first prompt."
	const owner = "Continue the terminal transcript check."
	f := newInteractiveFixture(t)
	runModeSaveInteractive(t, f)
	id, _, _ := f.createLead(t, goal)
	defer runModeExplain(t, f, id)()
	_, start := f.startAgentOf(t, id)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("The lead started in %v, want the saved Interactive.", start.GetRunMode())
	}
	f.waitThread(t, id, "the answer to the keeper's prompt", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			// The stand-in answers with its whole input, which for a new lead is the goal and then
			// the steps of the project's first phase (issue 1894).
			return item.GetTurn() == 1 && goalPart(item.GetText()) == "answer to "+goal
		})
	})
	f.log.wait(t, 15*time.Second, "the lead to finish the keeper's turn", id, sprintFiveIdle)
	// The stand-in names the opening input wrapped, as the pinned program names a paste of more
	// than two line breaks. The keeper confirmed that prompt as its own, so the thread holds the
	// opening input once, as the message of turn 1 that the server booked, and no turn that the
	// owner typed in the terminal with the program's wrapped text (issues 1913 and 1968).
	f.waitThread(t, id, "the opening input as the server's message", func(items []*webv1.ThreadItem) bool {
		for _, item := range items {
			if item.GetTurn() > 1 || strings.Contains(item.GetText(), "<pasted_content") {
				t.Fatalf("The opening input was booked as a turn of the owner: turn %d, %q.", item.GetTurn(), item.GetText())
			}
		}
		return true
	})

	http := *f.server.HTTPClient
	http.Timeout = 0
	terminal := lgtmv1connect.NewTerminalServiceClient(&http, f.server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	page, err := terminal.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{TerminalId: start.GetTerminalId()}))
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	if !page.Receive() || page.Msg().GetAttached() == nil {
		t.Fatalf("The terminal did not attach: %v.", page.Err())
	}
	attach := page.Msg().GetAttached().GetAttachId()
	// The page types into the agent's terminal with no claim (rule 9).
	if _, err := terminal.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attach, Sequence: 1, Data: []byte(owner + "\r"),
	})); err != nil {
		t.Fatal(err)
	}

	var turn uint64
	f.waitThread(t, id, "the terminal owner's prompt and answer in a second turn", func(items []*webv1.ThreadItem) bool {
		turn = 0
		for _, item := range items {
			if item.GetText() == owner && item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER &&
				item.GetNumber() == item.GetTurn() && item.GetTurn() > 1 {
				turn = item.GetTurn()
			}
			if turn != 0 && item.GetTurn() == turn && item.GetText() == "answer to "+owner {
				return true
			}
		}
		return false
	})
	f.log.wait(t, 15*time.Second, "the lead to finish the owner's turn", id, sprintFiveIdle)
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_stalls WHERE agent_id = $1 AND turn = $2)", id, turn) {
		t.Fatal("A stall wake interrupted the owner's turn, whose transcript made progress.")
	}
	if got := scalar[int](t, f.db, "SELECT count(*) FROM usage_turns WHERE agent_id = $1 AND has_counts", id); got != 2 {
		t.Fatalf("The ledger has %d turns with counts. Want both turns of the lead.", got)
	}
	if got := scalar[int64](t, f.db, "SELECT last_answer_turn FROM agents WHERE id = $1", id); got != int64(turn) {
		t.Fatalf("The last answer belongs to turn %d. Want %d.", got, turn)
	}
	// The opening input is the goal and the steps of the first phase in one prompt.
	prompts := runModePrompts(t, f.scripts)
	if len(prompts) != 2 || goalPart(prompts[0]) != goal || strings.Count(prompts[0], "\n") < 3 || prompts[1] != owner {
		t.Fatalf("The program read %q, want the goal with the steps of its phase, and the owner's prompt.", prompts)
	}

	compact := connect.NewRequest(&webv1.CompactAgentRequest{AgentId: id})
	compact.Header().Set("Lgtm-Request-Key", newPairedID())
	requested, err := f.agents.CompactAgent(ctx, compact)
	if err != nil {
		t.Fatal(err)
	}
	apiTurn := requested.Msg.GetTurn()
	f.waitThread(t, id, "the interactive compaction result", func(items []*webv1.ThreadItem) bool {
		notes := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)
		return len(notes) == 1 && notes[0].GetTurn() == apiTurn
	})
	f.log.wait(t, 15*time.Second, "the interactive compaction turn to end", id, sprintFiveIdle)

	if _, err := terminal.WriteTerminal(ctx, connect.NewRequest(&webv1.WriteTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attach, Sequence: 2, Data: []byte("/compact\r"),
	})); err != nil {
		t.Fatal(err)
	}
	f.waitThread(t, id, "the separate terminal compaction result", func(items []*webv1.ThreadItem) bool {
		notes := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)
		return len(notes) == 2 && notes[0].GetTurn() == apiTurn &&
			notes[1].GetTurn() > apiTurn && notes[1].GetTurn() == notes[1].GetNumber()
	})
}
