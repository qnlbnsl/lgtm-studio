package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests below check the delivery receipt of issues 1993 to 1995 with the cases of the second
// review of the merge of issue 1913, part A: a delayed hook of the owner with the same text, a Stop
// of the owner while a prompt of the server waits in the program's queue, and two such prompts.
// The program's records follow the receipt probe of issue 1992
// (docs/research/2026-12-05-real-claude-code-findings.md).

// beganItems returns the items that the fixture reported as having begun a turn.
func beganItems(f *transcriptReviewFixture) map[uint64]int {
	return deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
}

// deliveredItems returns the items that the fixture reported with an outcome.
func deliveredItems(f *transcriptReviewFixture, outcome linkv1.MessageDeliveryOutcome) map[uint64]int {
	found := map[uint64]int{}
	_, _, deliveries := reviewOutcomes(f)
	for _, d := range deliveries {
		if d.GetOutcome() == outcome {
			found[d.GetItem()]++
		}
	}
	return found
}

// queueBehindTheOwner opens a turn of the owner, with the prompt identifier p1, and lets the
// program queue the keeper's deliveries behind it, each named by its own prompt hook, which carries
// the running turn's identifier as the pinned program's hook does.
func queueBehindTheOwner(t *testing.T, f *transcriptReviewFixture, deliveries ...*nativeTurn) {
	t.Helper()
	s := f.nativeSession
	f.l.startAbort = make(chan struct{})
	s.turn = deliveries[0]
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner typed first.","prompt_id":"p1"`)
	if s.queued != deliveries[0] || s.turn == deliveries[0] {
		t.Fatalf("The keeper's delivery does not wait behind the owner's turn: %+v.", s.queued)
	}
	for _, d := range deliveries {
		s.queued = d
		d.displaced = true
		keeperReturned(t, d)
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(d)+`,"prompt_id":"p1"`)
		if !d.submitted || !d.fromQueue || s.queued != nil {
			t.Fatalf("The program did not queue the keeper's delivery %d.", d.t.number)
		}
	}
}

// TestNativeReceiptSameTextDuringTheHoldIsTheReceipt checks the receipt without a marker (decision
// of 2026-12-06), in the case that issue 1993 had decided by the marker. The owner cannot type while
// the keeper's hold lasts, so a prompt hook with the delivery's text after the keeper's Return is
// the receipt. A second hook with the same text is the owner's. The message is counted once, and
// no prompt is lost: the second becomes a prompt of the owner that the program queued.
func TestNativeReceiptSameTextDuringTheHoldIsTheReceipt(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	f.l.startAbort = make(chan struct{})
	keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build.", typing: true}
	keeperReturned(t, keeper)
	s.turn = keeper
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Fix the build.","prompt_id":"p1"`)
	if !keeper.submitted || s.turn != keeper || keeper.fromQueue {
		t.Fatal("The hook with the delivery's text during the hold was not its receipt.")
	}
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Fix the build.","prompt_id":"p1"`)
	_, prompts, deliveries := reviewOutcomes(f)
	if len(s.pending) != 1 || !s.pending[0].owned() || len(deliveries) != 1 || len(prompts) != 0 {
		t.Fatalf("The second hook was not a queued prompt of the owner: %d queued, %d reports.", len(s.pending), len(deliveries))
	}
}

// TestNativeReceiptOwnersStopBeginsNoQueuedDelivery checks issue 1994. A Stop of the owner while a
// prompt of the server waits in the program's queue does not report that prompt as begun, and a
// tool result settles only the prompts that its turn's records name. The record of the prompt
// corroborates its queued prompt's hook. A prompt that a tool result delivered inside the owner's
// turn is steered into that turn (finding 2 of the review of x8).
func TestNativeReceiptOwnersStopBeginsNoQueuedDelivery(t *testing.T) {
	t.Parallel()
	t.Run("a Stop of the owner", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		queueBehindTheOwner(t, f, keeper)
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer.","prompt_id":"p1"`)
		f.flushTranscriptEnd(true)
		if got := beganItems(f); got[9] != 0 {
			t.Fatal("The owner's Stop reported the server's queued prompt as begun.")
		}
		f.append(t, `{"type":"user","uuid":"q9","promptId":"p2","promptSource":"queued","message":{"content":`+keeperPrompt(keeper)+`}}`)
		f.pollTranscript()
		if got := beganItems(f); got[9] != 1 || s.turn != keeper || keeper.promptID != "p2" {
			t.Fatalf("The record of the server's prompt did not begin it: %v, identifier %q.", got, keeper.promptID)
		}
	})

	t.Run("a tool result", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		h := reviewHookState(f)
		keeper := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		queueBehindTheOwner(t, f, keeper)
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner's second prompt.","prompt_id":"p1"`)
		f.append(t, `{"type":"user","uuid":"o1","promptId":"p1","message":{"content":"The owner typed first."}}`)
		f.pollTranscript()
		reviewApply(t, h, `"hook_event_name":"PostToolUse","tool_name":"Bash","prompt_id":"p1"`)
		f.append(t, `{"type":"attachment","uuid":"a1","attachment":{"type":"queued_command","prompt":"The owner's second prompt."}}`)
		f.pollTranscript()
		_, _, deliveries := reviewOutcomes(f)
		if len(deliveries) != 0 {
			t.Fatal("A tool result settled the server's prompt that its records did not name.")
		}
		f.append(t, `{"type":"attachment","uuid":"a2","attachment":{"type":"queued_command","prompt":`+keeperPrompt(keeper)+`}}`)
		f.pollTranscript()
		if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED); got[9] != 1 || len(beganItems(f)) != 0 {
			t.Fatalf("The record of the server's prompt inside the owner's turn did not steer it into that turn: %v.", got)
		}
	})
}

// TestNativeReceiptTwoQueuedDeliveries checks issue 1995 and finding 2 of the review of x8. Two
// prompts of the server wait in the program's queue behind a turn of the owner. After its Stop the
// program runs both in one turn, and writes a record of each under its own prompt identifier. Each
// delivery binds its own identifier, not the running turn's. The first began the program's turn,
// which holds the answer; the second was steered into it and has no turn of its own. The Stop with
// the last identifier ends that one turn.
func TestNativeReceiptTwoQueuedDeliveries(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	first := &nativeTurn{t: newRunnerTurn(8), text: "The server's first prompt.", typing: true}
	second := &nativeTurn{t: newRunnerTurn(9), text: "The server's second prompt.", typing: true}
	queueBehindTheOwner(t, f, first, second)
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer.","prompt_id":"p1"`)
	f.flushTranscriptEnd(true)
	f.append(t, `{"type":"user","uuid":"q8","promptId":"p2","promptSource":"queued","message":{"content":`+keeperPrompt(first)+`}}
{"type":"user","uuid":"q9","promptId":"p3","promptSource":"queued","message":{"content":`+keeperPrompt(second)+`}}
{"type":"assistant","uuid":"a3","message":{"content":[{"type":"text","text":"Both answered."}]}}`)
	f.pollTranscript()
	if first.promptID != "p2" || second.promptID != "p3" {
		t.Fatalf("The queued deliveries bound the identifiers %q and %q.", first.promptID, second.promptID)
	}
	if got, steered := beganItems(f), deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED); got[8] != 1 || got[9] != 0 || steered[9] != 1 {
		t.Fatalf("The queued deliveries began as %v and were steered as %v.", got, steered)
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"Both answered.","prompt_id":"p3"`)
	f.flushTranscriptEnd(true)
	ends, _, deliveries := reviewOutcomes(f)
	// The program's one turn is turn 8 of the server, and it ends once, with its answer.
	if s.turn != nil || len(ends) != 2 || ends[1].GetTurn() != 8 || ends[1].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatalf("The queued deliveries' turn ended as %v; the open turn is %+v.", ends, s.turn)
	}
	var answer string
	for _, event := range f.events {
		if output := event.GetThreadOutput(); output.GetTurn() == 8 {
			answer += output.GetText().GetText()
		} else if output.GetTurn() == 9 && output.GetText().GetText() != "" {
			t.Fatalf("Turn 9 of the server holds output: %v.", output)
		}
	}
	if answer != "Both answered." {
		t.Fatalf("The turn of the server's first prompt holds the answer %q.", answer)
	}
	for _, d := range deliveries {
		if d.GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD {
			t.Fatalf("A delivery that the program used was withheld: %v.", d)
		}
	}
}

// TestNativeReceiptDirectPromptBeganItsTurn checks Delivery receipt rule 5 for a Prompt that the
// server sent to an idle agent with no dispatch order, so that no waiting row expects a report. The
// prompt hook that names the delivery's text during its hold is its receipt, and the keeper reports once that the
// delivery began its turn. The owner's prompt hook with the same text before it reports nothing.
func TestNativeReceiptDirectPromptBeganItsTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	f.l.startAbort = make(chan struct{})
	keeper := &nativeTurn{t: newRunnerTurn(7), text: "Read the notes.", typing: true}
	s.turn = keeper
	keeperReturned(t, keeper)
	if began := beganItems(f); len(began) != 0 {
		t.Fatalf("The keeper reported %v before any prompt hook.", began)
	}
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper)+`,"prompt_id":"p7"`)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper)+`,"prompt_id":"p7"`)
	if began := beganItems(f); !keeper.submitted || len(began) != 1 || began[7] != 1 {
		t.Fatalf("The receipt of the direct prompt reported %v (submitted %t), want item 7 as begun once.", began, keeper.submitted)
	}
}

// TestNativeReceiptSameTextQueuedInOrder checks the receipt without a marker (decision of
// 2026-12-06) for a delivery that the program queues. The keeper's delivery is queued behind a
// turn of the owner, and after its receipt the owner submits the same text, which the program
// queues too. The program's records of the two queued prompts carry the same text, and the keeper
// names them in the order of the program's queue: the delivery binds the first record's identifier
// and begins the turn once, and the owner's prompt is the second. Nothing is counted twice or lost.
func TestNativeReceiptSameTextQueuedInOrder(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build.", typing: true}
	queueBehindTheOwner(t, f, keeper)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Fix the build.","prompt_id":"p1"`)
	if len(s.pending) != 2 || s.pending[0] != keeper || !s.pending[1].owned() {
		t.Fatalf("The program's queue holds %d prompts, want the delivery and then the owner's.", len(s.pending))
	}
	owner := s.pending[1]
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer.","prompt_id":"p1"`)
	f.flushTranscriptEnd(true)
	f.append(t, `{"type":"user","uuid":"q1","promptId":"p2","promptSource":"queued","message":{"content":"Fix the build."}}
{"type":"user","uuid":"q2","promptId":"p3","promptSource":"queued","message":{"content":"Fix the build."}}
{"type":"assistant","uuid":"a3","message":{"content":[{"type":"text","text":"Built."}]}}`)
	f.pollTranscript()
	if keeper.promptID != "p2" || owner.promptID != "p3" {
		t.Fatalf("The delivery bound %q and the owner's prompt %q, want p2 and p3.", keeper.promptID, owner.promptID)
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"Built.","prompt_id":"p3"`)
	f.flushTranscriptEnd(true)
	ends, _, deliveries := reviewOutcomes(f)
	if got := beganItems(f); got[4] != 1 || len(deliveries) != 1 {
		t.Fatalf("The delivery was reported %v, with %d reports in all.", got, len(deliveries))
	}
	if s.turn != nil || len(ends) != 2 || ends[1].GetTurn() != 4 || ends[1].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatalf("The program's one turn ended as %v.", ends)
	}
}
