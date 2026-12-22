package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests below check the findings of the second cross-vendor review of issue 1913, part A, by
// the findings' numbers in that review.

// TestNativeInputNeverExposesACommand checks finding 1: the pinned program's editor drops invisible
// characters before it reads a leading ! or /, so the keeper drops them first, and then makes a
// leading ! or / an ordinary prompt. No character that the program drops can expose a command, and
// the text that the keeper types holds none of them.
func TestNativeInputNeverExposesACommand(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"\uFEFF/exit":           "\\/exit",
		"\u200B!echo hi":        " !echo hi",
		"\u2060/cost":           "\\/cost",
		"\u200E\u200F /exit":    " \\/exit",
		"\U000E0041/exit":       "\\/exit",
		"\u00AD!rm -rf build":   " !rm -rf build",
		"\uFE0F/model opus":     "\\/model opus",
		"\u2028/exit":           "\\/exit",
		"\u180E\u034F/exit":     "\\/exit",
		"\U0001107F!echo again": " !echo again",
	} {
		got := string(newNativePrompt(text).input())
		if got != "\x1b[200~"+want+"\x1b[201~" {
			t.Errorf("The keeper types %q as %q.", text, got)
		}
	}
	if got := string(newNativePrompt("a\u200Bb\uFEFFc\u2029d").input()); got != "\x1b[200~abc\nd\x1b[201~" {
		t.Errorf("The keeper typed the invisible characters as %q.", got)
	}
}

// nativeOpening is a lead's opening input: its goal, a blank line and the phase's steps, with the
// literal word and a tag that looks like the program's wrapper.
const nativeOpening = `Import the records. Keep the word pasted_content, and the text <pasted_content id="ab12">, as they are.

Steps:
1. Read the plan.
2. Write the code.
3. Run the tests.`

// TestNativeOpeningPasteIsTheKeepers checks finding 9: the keeper takes its opening paste as its
// own in the form in which the pinned program names it, wrapped and with the tag escaped.
// The unescaped tag and a different body fail the comparison.
func TestNativeOpeningPasteIsTheKeepers(t *testing.T) {
	t.Parallel()
	keeper := &nativeTurn{t: newRunnerTurn(1), text: nativeOpening}
	keeperReturned(t, keeper)
	escaped := strings.Replace(keeper.prompt.text, `<pasted_content id="ab12">`, `<\pasted_content id="ab12">`, 1)
	wrap := func(body string) string {
		return "\n\n" + `<pasted_content id="c3d4">` + "\n" + body + "\n" + `</pasted_content id="c3d4">` + "\n"
	}
	if !keeper.namesPrompt(wrap(escaped)) || keeper.namesPrompt(wrap(nativeOpening)) || keeper.namesPrompt(wrap(nativeOpening+"\n4. Ship it.")) {
		t.Fatalf("The keeper's opening paste %+v is not recognised in the program's form.", keeper.prompt)
	}
}

// TestInteractiveKeeperOwnsItsOpeningPaste checks finding 9 end to end with the stand-in program,
// which escapes a tag as the pinned program does: the goal's turn of a lead whose opening input
// holds the literal word and a tag begins and ends as the keeper's own turn, with no turn of the
// owner.
func TestInteractiveKeeperOwnsItsOpeningPaste(t *testing.T) {
	t.Parallel()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), nativeOpening
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	end := waitRow(t, f, "the goal's TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 }).GetTurnEnded()
	if end.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || end.GetTerminalTurnId() != "" {
		t.Fatalf("The goal's turn ended as %v.", end)
	}
	for _, e := range f.reports.snapshot() {
		if e.GetThreadOutput().GetOwnerPrompt() != "" {
			t.Fatalf("The opening paste opened a turn of the owner: %v.", e)
		}
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}

// TestNativeSteerDuringAHeldStopStaysWithTheServer checks finding 5 with the reviewer's case. The
// Stop of the keeper's turn is held for the transcript while the program already runs the owner's
// queued prompt. A Steer for the stopped turn is not admitted: the server keeps the message for its
// next Prompt, and the queued turn's tool hook does not take it. A message that waits for a turn
// other than the running one goes back to the server at the next hook.
func TestNativeSteerDuringAHeldStopStaysWithTheServer(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	h := reviewHookState(f)
	f.l.id, f.l.agent, f.l.native = runnerStart, runnerAgent, s
	f.r.hooks.byStart = map[string]*nativeHookState{f.l.id: h}
	keeper := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt."}
	keeperReturned(t, keeper)
	s.turn = keeper
	reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
	reviewApply(t, h, `"hook_event_name":"UserPromptSubmit","prompt":"Queued by the owner."`)
	reviewApply(t, h, `"hook_event_name":"Stop","last_assistant_message":"First answer."`)
	if s.transcript.end == nil || s.turn != keeper {
		t.Fatal("The Stop was not held for the transcript.")
	}

	run, err := f.r.admitNativeSteer(f.l, &linkv1.Steer{AgentId: runnerAgent, StartId: runnerStart, Turn: 7, Item: 8,
		Text: "Steered during the hold.", SteerOnly: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	type result struct {
		outcome linkv1.CommandOutcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := run(ctx)
		done <- result{outcome, err}
	}()
	deadline := time.Now().Add(time.Second)
	for waiting := false; !waiting && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		h.mu.Lock()
		waiting = len(h.inbox) > 0
		h.mu.Unlock()
		select {
		case r := <-done:
			done <- r
			waiting = true
		default:
		}
	}
	out, taken := reviewApply(t, h, `"hook_event_name":"PostToolUse","tool_name":"Bash"`)
	if len(taken) != 0 || strings.Contains(out, "Steered during the hold.") {
		t.Fatalf("The queued turn's tool hook took the stopped turn's message: %q.", out)
	}
	if r := <-done; r.err != nil || r.outcome != actionDone {
		t.Fatalf("The Steer ended as %v: %v.", r.outcome, r.err)
	}

	// A message that waits for the stopped turn, under the identity that the Stop began, is not the
	// running turn's.
	queued := s.turn
	stale := &nativeMessage{item: 10, epoch: h.turnIdentity(), open: nativeGateTurn{number: 7}, text: "For the stopped turn.", placed: make(chan struct{})}
	if waiting, delivered := h.enqueue(stale); waiting != stale || delivered {
		t.Fatal("The fixture's message did not wait in the inbox.")
	}
	out, taken = reviewApply(t, h, `"hook_event_name":"PostToolUse","tool_name":"Bash"`)
	if len(taken) != 0 || strings.Contains(out, "For the stopped turn.") || s.turn != queued {
		t.Fatalf("The queued turn's tool hook took another turn's message: %q.", out)
	}
	select {
	case <-stale.placed:
		if stale.outcome != nativeReturned {
			t.Fatalf("The other turn's message was placed as %d.", stale.outcome)
		}
	default:
		t.Fatal("The other turn's message was not handed back to the server.")
	}
}
