package agents

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
)

// The tests below check the findings of the cross-vendor review of issue 1913, part A, by the
// findings' numbers in that review.

// keeperReturned says that the keeper typed a turn's text and wrote its Return.
func keeperReturned(t *testing.T, turn *nativeTurn) {
	turn.typing, turn.returned = true, true
	turn.prompt = newNativePrompt(turn.text)
	turn.hold = heldDelivery(t, turn.text)
}

// keeperPrompt is the keeper's prompt of a turn, as the program's hook and transcript name it,
// quoted as a JSON string.
func keeperPrompt(turn *nativeTurn) string {
	return hookText(turn.prompt.text)
}

// reviewOutcomes returns the ends of turns, the owner's prompts and the delivery reports of a
// fixture.
func reviewOutcomes(f *transcriptReviewFixture) (ends []*linkv1.TurnEnded, prompts []string, deliveries []*linkv1.MessageDelivered) {
	for _, event := range f.events {
		if end := event.GetTurnEnded(); end != nil {
			ends = append(ends, end)
		}
		if text := event.GetThreadOutput().GetOwnerPrompt(); text != "" {
			prompts = append(prompts, text)
		}
		if delivered := event.GetMessageDelivered(); delivered != nil {
			deliveries = append(deliveries, delivered)
		}
	}
	return ends, prompts, deliveries
}

// turnAnswer returns the text that a keeper's turn reported.
func turnAnswer(f *transcriptReviewFixture, turn uint64) string {
	var answer strings.Builder
	for _, event := range f.events {
		if output := event.GetThreadOutput(); output.GetTurn() == turn && output.GetTerminalTurnId() == "" {
			answer.WriteString(output.GetText().GetText())
		}
	}
	return answer.String()
}

// TestNativeOnlyTheKeepersReturnMakesAPromptItsOwn checks finding 1. A prompt hook is the keeper's
// only after the keeper wrote its Return, and only when it names the delivery's text. An owner's
// prompt keeps the text that the program named, wrapper-shaped text included.
func TestNativeOnlyTheKeepersReturnMakesAPromptItsOwn(t *testing.T) {
	t.Parallel()
	t.Run("the owner's same text before the keeper's Return", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		keeper := &nativeTurn{t: newRunnerTurn(4), text: "Fix the build.", typing: true}
		s.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Fix the build."`)
		_, prompts, _ := reviewOutcomes(f)
		if keeper.submitted || s.turn == keeper || len(prompts) != 1 || prompts[0] != "Fix the build." {
			t.Fatalf("The owner's prompt was taken as the keeper's: submitted %t, prompts %q.", keeper.submitted, prompts)
		}
		keeperReturned(t, keeper)
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
		if !keeper.submitted || !keeper.fromQueue {
			t.Fatal("The keeper's own prompt after its Return was not taken as its own.")
		}
	})

	for _, tc := range []struct {
		name     string
		reported func(keeper *nativeTurn) string
	}{
		{"another text", func(k *nativeTurn) string { return "Say goodbye" }},
		{"the text after a word", func(k *nativeTurn) string { return "x " + k.prompt.text }},
		{"the text after a line", func(k *nativeTurn) string { return "Note:\n" + k.prompt.text }},
		{"the text inside another wrapper", func(k *nativeTurn) string { return "<other>\n" + k.prompt.text + "\n</other>" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newTranscriptReviewFixture(t)
			s := f.nativeSession
			keeper := &nativeTurn{t: newRunnerTurn(4), text: "Say hello"}
			keeperReturned(t, keeper)
			s.turn = keeper
			f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+hookText(tc.reported(keeper)))
			if keeper.submitted || s.turn == keeper {
				t.Fatalf("The keeper took %q as its prompt.", tc.reported(keeper))
			}
		})
	}

	for _, typed := range []string{"line 1\nline 2\nline 3\nline 4", strings.Repeat("word ", 180), "/cost"} {
		keeper := &nativeTurn{t: newRunnerTurn(4), text: typed}
		keeperReturned(t, keeper)
		for _, form := range programForms(keeper.prompt.text) {
			if !keeper.namesPrompt(form) {
				t.Errorf("The keeper did not take %q as the receipt of %q.", form, typed)
			}
		}
	}

	f := newTranscriptReviewFixture(t)
	wrapped := "\n\n<pasted_content id=\"c701\">\nrow 1\nrow 2\nrow 3\nrow 4\n</pasted_content id=\"c701\">\n"
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+hookText(wrapped))
	if _, prompts, _ := reviewOutcomes(f); len(prompts) != 1 || prompts[0] != wrapped {
		t.Fatalf("The owner's prompt was stored as %q.", prompts)
	}
}

// programForms are the forms in which the pinned program names a prompt that the keeper typed: as
// typed, and wrapped as a pasted block (the receipt probe of issue 1992).
func programForms(typed string) []string {
	return []string{strings.TrimRightFunc(typed, nativePromptSpace), "\n\n<pasted_content id=\"c701\">\n" + typed + "\n</pasted_content id=\"c701\">\n"}
}

// TestNativeTranscriptMatchesAPromptByItsIdentifier checks finding 1: the transcript's record of a
// prompt belongs to the open turn by the program's identifier of the prompt, when both carry one.
func TestNativeTranscriptMatchesAPromptByItsIdentifier(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Again.","prompt_id":"first"`)
	turn := f.currentTranscriptTurn()
	f.append(t, `{"type":"user","uuid":"other","promptId":"second","message":{"content":"Again."}}
{"type":"assistant","uuid":"answer","message":{"content":[{"type":"text","text":"Not this turn's answer."}]}}`)
	f.pollTranscript()
	if got := f.answer(turn.transcript.terminalID); got != "" {
		t.Fatalf("The record of another prompt with the same text was read into the turn: %q.", got)
	}
}

// TestNativeQueuedPromptRecordWaitsForItsTurn checks finding 3 with the reviewer's case: the
// keeper saw the record of the queued prompt after the first Stop, and the second Stop came after
// the transcript's hold. The first turn keeps its own answer, once, and the queued turn has its own.
func TestNativeQueuedPromptRecordWaitsForItsTurn(t *testing.T) {
	t.Parallel()
	// The terminal hold uses a real process. Only the transcript runs on simulated time.
	keeper := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt."}
	keeperReturned(t, keeper)
	synctest.Test(t, func(t *testing.T) {
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		s.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Queued by the owner."`)
		if len(s.pending) != 1 {
			t.Fatalf("The owner's prompt did not wait in the program's queue: %d.", len(s.pending))
		}
		queued := s.pending[0]
		f.append(t, `{"type":"user","uuid":"p1","message":{"content":`+keeperPrompt(keeper)+`}}
{"type":"assistant","uuid":"a1","message":{"content":[{"type":"text","text":"First answer."}]}}`)
		f.pollTranscript()
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"First answer."`)
		f.append(t, `{"type":"user","uuid":"p2","message":{"content":"Queued by the owner."}}
{"type":"assistant","uuid":"a2","message":{"content":[{"type":"text","text":"Queued answer."}]}}`)
		f.pollTranscript()
		if nativeTranscriptPromptHold != 2*time.Second {
			t.Fatalf("Prompt hold = %v", nativeTranscriptPromptHold)
		}
		time.Sleep(nativeTranscriptPromptHold + time.Nanosecond)
		f.pollTranscript()
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"Queued answer."`)
		f.flushTranscriptEnd(true)
		if got := turnAnswer(f, 7); got != "First answer." {
			t.Fatalf("The first turn reported %q.", got)
		}
		ends, prompts, _ := reviewOutcomes(f)
		if len(ends) != 2 || len(prompts) != 1 {
			t.Fatalf("The turns ended as %v with the owner's prompts %q.", ends, prompts)
		}
		if got := f.answer(queued.transcript.terminalID); got != "Queued answer." {
			t.Fatalf("The queued turn reported %q.", got)
		}
	})
}

// reviewHookState returns a hook state of a fixture's session, which applies hooks as the gate does.
func reviewHookState(f *transcriptReviewFixture) *nativeHookState {
	s := f.nativeSession
	s.adapter = &nativeAdapter{signal: claudeNativeSignal}
	return &nativeHookState{r: f.r, l: f.l, s: s, held: map[uint64]*nativeHeld{}}
}

func reviewApply(t *testing.T, h *nativeHookState, fields string) (string, []*nativeMessage) {
	t.Helper()
	out, taken, _ := h.apply(t.Context(), h.s, []byte(`{"session_id":"fixture",`+fields+`}`), nil, time.Now())
	return out, taken
}

// TestNativeQueuedTurnOpensAtItsFirstHook checks finding 2. The program starts a queued prompt
// right after the Stop of the turn before it, whose end the keeper holds for its transcript. A hook
// of a tool call of the queued turn ends the earlier turn first, so a request or a message of the
// new turn is not filed under the earlier turn.
func TestNativeQueuedTurnOpensAtItsFirstHook(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	h := reviewHookState(f)
	keeper := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt."}
	keeperReturned(t, keeper)
	s.turn = keeper
	reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
	reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":"Queued by the owner."`)
	reviewApply(t, h, `"hook_event_name":"Stop","last_assistant_message":"First answer."`)
	if s.transcript.end == nil {
		t.Fatal("The Stop was not held for the transcript.")
	}
	reviewApply(t, h, `"hook_event_name":"PostToolUse","tool_name":"Bash"`)
	s.r.mu.Lock()
	gate := s.gateTurnLocked()
	s.r.mu.Unlock()
	if gate.number != 0 || gate.terminal == "" || s.turn == keeper {
		t.Fatalf("The queued turn's tool call belongs to %+v.", gate)
	}
	if ends, _, _ := reviewOutcomes(f); len(ends) != 1 || ends[0].GetTurn() != 7 || turnAnswer(f, 7) != "First answer." {
		t.Fatalf("The earlier turn ended as %v with %q.", ends, turnAnswer(f, 7))
	}
}

// TestNativeOwnersEarlyEscapeEndsTheOwnersTurn checks finding 6. The owner submits a prompt and
// presses Escape before its first output; the program fires no Stop and writes no interruption. The
// screen's return to the editor after that Escape ends the owner's turn as cancelled, so the owner's
// next prompt opens a turn of its own.
func TestNativeOwnersEarlyEscapeEndsTheOwnersTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner's first prompt."`)
	first := s.turn
	if first == nil || !first.owned() {
		t.Fatalf("The owner's prompt opened %+v.", first)
	}
	s.r.mu.Lock()
	s.trackNativeScreenLocked(screen.Observation{State: screen.Working, Input: screen.Empty}, true, 0)
	ended, outcome := s.trackNativeScreenLocked(screen.Observation{State: screen.Idle, Input: screen.Occupied, EditorText: "The owner's first prompt."}, true, first.submitRevision+1)
	s.r.mu.Unlock()
	if ended != first || outcome != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		t.Fatalf("The owner's Escape ended %+v as %v.", ended, outcome)
	}
	s.finishTurn(ended, outcome)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner's second prompt."`)
	if s.turn == nil || s.turn == first || len(s.pending) != 0 {
		t.Fatalf("The owner's second prompt was queued behind the cancelled turn: open %+v, waiting %d.", s.turn, len(s.pending))
	}
}

// TestNativeQueuedPromptKeepsTheRunningTurnsMessage checks finding 7 with the reviewer's case. A
// server message waits for the running turn's next tool hook when the owner queues a prompt. The
// message stays with the running turn, and its next tool hook delivers it.
func TestNativeQueuedPromptKeepsTheRunningTurnsMessage(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	h := reviewHookState(f)
	keeper := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt."}
	keeperReturned(t, keeper)
	s.turn = keeper
	reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
	m := &nativeMessage{item: 9, epoch: h.turnIdentity(), open: nativeGateTurn{number: 7}, text: "Steered into the turn.", placed: make(chan struct{})}
	if queued, delivered := h.enqueue(m); queued != m || delivered {
		t.Fatal("The message did not wait in the inbox.")
	}
	reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":"Queued by the owner."`)
	select {
	case <-m.placed:
		t.Fatalf("The owner's queued prompt placed the running turn's message as %d.", m.outcome)
	default:
	}
	out, taken := reviewApply(t, h, `"hook_event_name":"PostToolUse","tool_name":"Bash"`)
	if len(taken) != 1 || taken[0] != m || !strings.Contains(out, "Steered into the turn.") {
		t.Fatalf("The running turn's tool hook delivered %d messages: %q.", len(taken), out)
	}
}

// TestNativeIdleScreenNeverEndsAHookTurn checks finding 10: a screen that reads idle and empty for
// a long time ends no turn that a hook opened.
func TestNativeIdleScreenNeverEndsAHookTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	queued := &nativeTurn{t: newRunnerTurn(0), text: "Queued.", submitted: true, fromQueue: true,
		transcript: nativeTranscriptTurn{terminalID: "queued"}}
	s.turn = queued
	idle := screen.Observation{State: screen.Idle, Input: screen.Empty}
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	for range 3 {
		if ended, _ := s.trackNativeScreenLocked(idle, true, 0); ended != nil {
			t.Fatalf("An idle screen ended the queued turn %+v.", ended)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s.turn != queued {
		t.Fatal("An idle screen closed the queued turn.")
	}
}

func hookText(text string) string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(text)
	return `"` + quoted + `"`
}
