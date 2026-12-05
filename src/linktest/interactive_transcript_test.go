package linktest

import (
	"context"
	"slices"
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
	const goal = "The keeper types the first prompt."
	const owner = "Continue the terminal transcript check."
	f := newAccountUsageFixture(t)
	runModeSaveInteractive(t, f)
	id, _, _ := f.createLead(t, goal)
	defer runModeExplain(t, f, id)()
	_, start := f.startAgentOf(t, id)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("The lead started in %v, want the saved Interactive.", start.GetRunMode())
	}
	f.waitThread(t, id, "the answer to the keeper's prompt", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetTurn() == 1 && item.GetText() == "answer to "+goal
		})
	})
	f.log.wait(t, 15*time.Second, "the lead to finish the keeper's turn", id, sprintFiveIdle)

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
	// The first page of an agent's terminal claims the input among the pages, as the website does.
	// This is no change of who holds the agent.
	if _, err := terminal.TakeOverTerminal(t.Context(), connect.NewRequest(&webv1.TakeOverTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attach,
	})); err != nil {
		t.Fatalf("The page could not type into the agent's terminal: %v.", err)
	}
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
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, []string{goal, owner}) {
		t.Fatalf("The program read %q, want the goal and the owner's prompt.", prompts)
	}
}
