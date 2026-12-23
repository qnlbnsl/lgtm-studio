package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
)

// TestNativeOwnerTurnHoldsTheKeepersPrompt checks the decision of 2026-12-04 on rule 15: a turn
// that the owner typed is a turn for the keeper's own prompts and for the wait of a close. A prompt
// of the keeper that the program has not taken waits behind the owner's turn, the program does not
// count as idle while that turn runs, and the prompt is the session's turn again at the turn's end.
// A cancellation that names the waiting prompt ends the prompt and leaves the owner's turn running.
func TestNativeOwnerTurnHoldsTheKeepersPrompt(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	f.l.startAbort = make(chan struct{})
	booked := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt."}
	s.turn = booked

	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner typed this."`)
	s.r.mu.Lock()
	owner, queued, idle := s.turn, s.queued, s.idleLocked()
	s.r.mu.Unlock()
	if owner == booked || !owner.owned() || !owner.submitted || queued != booked || !booked.displaced || booked.submitted {
		t.Fatalf("The owner's prompt did not open its own turn before the waiting prompt. Got turn %+v and queue %+v.", owner, queued)
	}
	if idle {
		t.Fatal("The program counts as idle while the owner's turn runs.")
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer."`)
	f.flushTranscriptEnd(true)
	s.r.mu.Lock()
	current, queued := s.turn, s.queued
	s.r.mu.Unlock()
	if current != booked || queued != nil {
		t.Fatalf("The waiting prompt is not the session's turn after the owner's turn. Got turn %+v and queue %+v.", current, queued)
	}
	var opened, ended string
	for _, event := range f.events {
		if output := event.GetThreadOutput(); output.GetOwnerPrompt() == "The owner typed this." {
			opened = output.GetTerminalTurnId()
		}
		if end := event.GetTurnEnded(); end != nil {
			if end.GetTurn() != 0 || end.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
				t.Fatalf("The turn's end is %v, want the finished turn of the owner.", end)
			}
			ended = end.GetTerminalTurnId()
		}
	}
	if opened == "" || ended != opened || f.answer(opened) != "The owner's answer." {
		t.Fatalf("The owner's turn did not open, answer and end under one identifier. Got %q and %q.", opened, ended)
	}

	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner typed again."`)
	l := f.l
	l.agent, l.native = "agent", s
	action := s.r.admitNativeCancel(l, &linkv1.CancelTurn{AgentId: "agent", StartId: "start", Turn: 7}, nil)
	if outcome, err := action(t.Context()); err != nil || outcome != actionDone {
		t.Fatalf("The cancellation of the waiting prompt gave %v and %v.", outcome, err)
	}
	s.r.mu.Lock()
	current, queued = s.turn, s.queued
	s.r.mu.Unlock()
	if current == nil || !current.owned() || queued != nil || !booked.cancelled {
		t.Fatalf("The cancellation did not end only the waiting prompt. Got turn %+v and queue %+v.", current, queued)
	}
	last := f.events[len(f.events)-1].GetTurnEnded()
	if last.GetTurn() != 7 || last.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		t.Fatalf("The waiting prompt ended as %v, want the cancelled turn 7.", last)
	}
}

func TestNativePromptArrivesDuringTheOwnersTurn(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	l := f.l
	l.agent, l.native = "agent", s
	l.turn = newRunnerTurn(1)
	l.turn.finished = true
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner pressed Return first."`)
	owner := s.turn

	const text = "The builder finished its turn."
	run, err := s.r.admitNativePrompt(l, &linkv1.Prompt{
		AgentId: "agent", StartId: "start", Turn: 7, Text: text,
	}, nil)
	if err != nil || run == nil {
		t.Fatalf("The keeper could not admit the notice: %v.", err)
	}
	waiting := s.queued
	if owner == nil || s.turn != owner || waiting == nil || waiting.t.number != 7 || waiting.text != text {
		t.Fatal("The keeper did not hold the notice behind the owner's turn.")
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer."`)
	f.flushTranscriptEnd(true)
	if s.turn != waiting || s.queued != nil {
		t.Fatal("The notice did not become the next prompt after the owner's turn.")
	}

	keeperReturned(t, waiting)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(waiting))
	for _, event := range f.events {
		if delivery := event.GetMessageDelivered(); delivery.GetItem() == 7 &&
			delivery.GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
			return
		}
	}
	t.Fatal("The keeper did not report that the notice began its own turn.")
}

// TestNativeScreenLeavesTheOwnersTurnAndItsQueuedPrompt checks the screen's end of a turn beside a
// turn that the owner typed: a screen that returns to the editor after the owner's Escape, which
// came after the owner's submission, ends the owner's turn as cancelled, because the pinned program
// sends no Stop then (finding 6 of the review of issue 1913, part A). The prompt that waits behind
// it was never typed, so it becomes the next prompt to type, and the screen holds no record of it
// to erase.
func TestNativeScreenLeavesTheOwnersTurnAndItsQueuedPrompt(t *testing.T) {
	t.Parallel()
	owner := &nativeTurn{t: newRunnerTurn(0), text: "The owner typed this.", submitted: true}
	waiting := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt.", displaced: true}
	s := nativeSession{turn: owner, queued: waiting, screenState: nativeScreenState{hook: nativeWorking}}
	s.trackNativeScreenLocked(drawnEmpty(screen.Working), true, 0)
	if ended, outcome := s.trackNativeScreenLocked(drawnEmpty(screen.Idle), true, 3); ended != owner ||
		outcome != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED || s.turn != waiting || s.queued != nil || waiting.submitted {
		t.Fatalf("The screen ended %p as %v, the open turn is %p and the waiting prompt %p.", ended, outcome, s.turn, s.queued)
	}
	if s.screenState.hook != nativeIdle || s.screenState.typed.turn != nil || s.screenState.restore.turn != nil {
		t.Fatalf("The hook state is %s with the typed record %+v and the restored record %+v, want idle without a record.",
			s.screenState.hook, s.screenState.typed, s.screenState.restore)
	}
}
