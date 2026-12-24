package agents

import (
	"encoding/json"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests below check the findings of the review of x8, which the keeper's paired checks in
// src/server/integration/link drive through the runner and the server together where the decision asks for it.

// TestNativeAdmitsANewerDispatchOfAWithheldItem checks finding 1. The keeper withheld item 9, which
// the server sends again with a newer dispatch order: the keeper admits it once the earlier attempt
// finished and left the session, and refuses a dispatch that is not newer.
func TestNativeAdmitsANewerDispatchOfAWithheldItem(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s, l := f.nativeSession, f.l
	l.agent, l.native = "agent", s
	l.turn, l.latest, l.dispatchOrder = newRunnerTurn(9), 9, 5
	l.turn.finished = true
	prompt := func(order uint64) *linkv1.Prompt {
		return &linkv1.Prompt{AgentId: "agent", StartId: "start", Turn: 9, Text: "The server's prompt.", DispatchOrder: order}
	}
	if _, err := s.r.admitNativePrompt(l, prompt(5), nil); err != nil || s.turn != nil {
		t.Fatalf("A dispatch that is not newer was admitted: %v, %+v.", err, s.turn)
	}
	if _, err := s.r.admitNativePrompt(l, prompt(6), nil); err != nil || s.turn == nil || s.turn.t.number != 9 || !s.turn.dispatched {
		t.Fatalf("The newer dispatch of the withheld item was refused: %v, %+v.", err, s.turn)
	}
}

// TestNativeReceiptNeedsTheProgramsEvidence checks finding 3. Only the program's prompt hook is a
// receipt by itself, when it names the delivery during the hold. A transcript record can corroborate
// a hook: the record of a queued delivery must come from the
// program's queue under an identifier of its own, and a record of a delivery beside a tool result
// needs a PostToolUse hook after the keeper's Return.
func TestNativeReceiptNeedsTheProgramsEvidence(t *testing.T) {
	t.Parallel()
	t.Run("a prompt with different text", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		f.l.startAbort = make(chan struct{})
		keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build."}
		keeperReturned(t, keeper)
		s.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+hookText("Read this.\n"+keeper.prompt.text)+`,"prompt_id":"p1"`)
		if keeper.submitted || s.turn == keeper {
			t.Fatal("A different prompt was taken as the keeper's delivery.")
		}
	})

	t.Run("a record that is not the program's record of the queue", func(t *testing.T) {
		t.Parallel()
		for name, record := range map[string]string{
			"without the source":         `"promptId":"p2"`,
			"with the hook's identifier": `"promptId":"p1","promptSource":"queued"`,
		} {
			f := newTranscriptReviewFixture(t)
			keeper := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
			queueBehindTheOwner(t, f, keeper)
			f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer.","prompt_id":"p1"`)
			f.flushTranscriptEnd(true)
			f.append(t, `{"type":"user","uuid":"q9",`+record+`,"message":{"content":`+keeperPrompt(keeper)+`}}`)
			f.pollTranscript()
			if _, _, deliveries := reviewOutcomes(f); len(deliveries) != 0 {
				t.Fatalf("A record %s was taken as the receipt: %v.", name, deliveries)
			}
		}
	})

	t.Run("a record beside a tool result", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		h := reviewHookState(f)
		keeper := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		queueBehindTheOwner(t, f, keeper)
		f.append(t, `{"type":"user","uuid":"o1","promptId":"p1","message":{"content":"The owner typed first."}}
{"type":"attachment","uuid":"a1","attachment":{"type":"queued_command","prompt":`+hookText("Read this.\n"+keeper.prompt.text)+`}}
{"type":"attachment","uuid":"a2","attachment":{"type":"queued_command","prompt":`+keeperPrompt(keeper)+`}}`)
		f.pollTranscript()
		if _, _, deliveries := reviewOutcomes(f); len(deliveries) != 0 {
			t.Fatalf("A record beside no tool result after the Return was taken as the receipt: %v.", deliveries)
		}
		reviewApply(t, h, `"hook_event_name":"PostToolUse","tool_name":"Bash","prompt_id":"p1"`)
		if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED); got[9] != 1 {
			t.Fatalf("The tool result did not complete the evidence of the held record: %v.", got)
		}
	})
}

// TestNativeReceiptExpiresWithoutAHook checks finding 4. A delivery whose Return the keeper wrote
// and that no prompt hook named in time stays with the server: the keeper reports it as withheld
// once and takes it out of the session. A delivery that its hook named is not touched.
func TestNativeReceiptExpiresWithoutAHook(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	f.l.startAbort = make(chan struct{})
	keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build.", dispatched: true}
	keeperReturned(t, keeper)
	s.turn = keeper
	s.expireReceipt(keeper)
	s.expireReceipt(keeper)
	if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD); got[4] != 1 || s.turn != nil || !keeper.t.finished {
		t.Fatalf("The delivery with no hook was withheld %v times; the open turn is %+v.", got, s.turn)
	}

	named := &nativeTurn{t: newRunnerTurn(5), text: "Fix the tests.", dispatched: true}
	keeperReturned(t, named)
	s.turn = named
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(named)+`,"prompt_id":"p5"`)
	s.expireReceipt(named)
	if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD); got[5] != 0 || s.turn != named {
		t.Fatalf("A delivery that its hook named expired: %v.", got)
	}
}

// TestNativeLateStopAndClearEndNoLaterTurn checks finding 5. A Stop names the prompt of the turn
// that it closes: a late Stop of a turn that ended does not close the turn that the program took
// from its queue after it. A clear retires the old session: the deliveries of the keeper that it
// queued and did not use stay with the server, none opens a turn, and a late hook of the old
// session changes nothing.
func TestNativeLateStopAndClearEndNoLaterTurn(t *testing.T) {
	t.Parallel()
	t.Run("a late Stop", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		queueBehindTheOwner(t, f, keeper)
		// The screen ends the owner's interrupted turn, and the program opens the queued delivery.
		s.r.mu.Lock()
		s.endTurnLocked(false)
		s.r.mu.Unlock()
		s.flushQueue()
		if s.turn != keeper {
			t.Fatalf("The queued delivery did not open after the owner's turn: %+v.", s.turn)
		}
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer.","prompt_id":"p1"`)
		f.flushTranscriptEnd(true)
		if s.turn != keeper {
			t.Fatal("The late Stop of the owner's turn ended the queued delivery's turn.")
		}
	})

	t.Run("a clear", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		queueBehindTheOwner(t, f, keeper)
		s.endForClear()
		if s.turn != nil || !keeper.t.finished {
			t.Fatalf("The clear opened the old session's queued delivery: %+v.", s.turn)
		}
		// The owner's running turn ends, as cancelled, and it is the only turn that ends.
		if ends, _, _ := reviewOutcomes(f); len(ends) != 1 || ends[0].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
			t.Fatalf("The clear ended the turns %v, want the running turn as cancelled.", ends)
		}
		if got := deliveredItems(f, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD); got[9] != 1 {
			t.Fatalf("The old session's unused delivery was withheld %v times.", got)
		}
		s.transcript.sessions = map[string]bool{"old": true}
		before := len(f.events)
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"A late prompt.","session_id":"old"`)
		if len(f.events) != before || s.turn != nil {
			t.Fatal("A late hook of the retired session opened a turn.")
		}
	})

	t.Run("a clear at idle and identifiers that start again", func(t *testing.T) {
		t.Parallel()
		// Issue 2009: the new session can name its first prompt with an identifier that a turn of
		// the old session ended with. The clear forgets the old identifiers, and the retired-session
		// rule still drops a late Stop of the old session.
		const oldID = "f02739e4-93f5-4219-8dac-16950f349fe0"
		const newID = "0b0c1a52-7a43-4c57-9d0e-3f4c5f1f2a77"
		var events []*linkv1.Event
		s, home := nativeTranscriptChangeFixture(t, oldID, &events)
		path := filepath.Join(home, "projects", "checkout", newID+".jsonl")
		hook := func(session string, fields map[string]string) {
			t.Helper()
			fields["session_id"] = session
			if session == newID {
				fields["transcript_path"] = path
			}
			line, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			signal, ok := claudeNativeSignal(line)
			if !ok {
				t.Fatal("The fixture hook could not be read.")
			}
			s.readTranscriptHook(line, signal)
			s.flushTranscriptEnd(true)
		}
		ends := func() int {
			count := 0
			for _, event := range events {
				if event.GetTurnEnded() != nil {
					count++
				}
			}
			return count
		}
		hook(oldID, map[string]string{"hook_event_name": "UserPromptSubmit", "prompt": "The old question.", "prompt_id": "1"})
		hook(oldID, map[string]string{"hook_event_name": "Stop", "last_assistant_message": "The old answer.", "prompt_id": "1"})
		if ends() != 1 || s.turn != nil {
			t.Fatalf("The old session's turn did not end: %d ends, turn %+v.", ends(), s.turn)
		}
		hook(newID, map[string]string{"hook_event_name": "SessionStart", "source": "clear"})
		hook(newID, map[string]string{"hook_event_name": "UserPromptSubmit", "prompt": "The new question.", "prompt_id": "1"})
		opened := s.turn
		if opened == nil || !opened.submitted {
			t.Fatal("The new session's prompt opened no turn.")
		}
		hook(oldID, map[string]string{"hook_event_name": "Stop", "last_assistant_message": "The old answer.", "prompt_id": "1"})
		if ends() != 1 || s.turn != opened {
			t.Fatal("A late Stop of the retired session ended the new session's turn.")
		}
		hook(newID, map[string]string{"hook_event_name": "Stop", "last_assistant_message": "The new answer.", "prompt_id": "1"})
		if ends() != 2 || s.turn != nil {
			t.Fatalf("The new session's Stop did not end its turn: %d ends, turn %+v.", ends(), s.turn)
		}
	})
}
