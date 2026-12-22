package runner

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestNativePromptOfTheKeeperInTheProgramsForms checks contradiction 1 of issue 1913 with the
// receipt of issue 1992: the keeper's long prompt, which the pinned program names wrapped in
// <pasted_content>, begins and ends its turn as a short prompt does, because the text inside the
// wrapper is the typed text.
func TestNativePromptOfTheKeeperInTheProgramsForms(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	keeper := &nativeTurn{t: newRunnerTurn(4), text: "line 1\nline 2\nline 3\nline 4"}
	keeperReturned(t, keeper)
	s.turn = keeper
	wrapped := "\n\n<pasted_content id=\"c701\">\n" + keeper.prompt.text + "\n</pasted_content id=\"c701\">\n"
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+hookText(wrapped))
	if s.turn != keeper || !keeper.submitted || s.queued != nil {
		t.Fatalf("The keeper's long prompt did not begin its turn: the open turn is %+v.", s.turn)
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The answer."`)
	f.flushTranscriptEnd(true)
	if s.turn != nil || len(f.events) == 0 || f.events[len(f.events)-1].GetTurnEnded().GetTurn() != 4 {
		t.Fatalf("The keeper's long prompt did not end its turn: the open turn is %+v.", s.turn)
	}
}

// TestNativeInputNeverTypesACommand checks contradiction 7 of issue 1913: the keeper types no
// message in a form that the program runs as a shell command or as a command of its own. The pinned
// program switches to its shell mode on a first character !, and a leading space prevents that. It
// runs a text whose first character after white space is / as a command, and a backslash before the
// / prevents that (the check first_characters of scripts/real-program-check). A trailing space
// keeps a literal focus-report suffix in the prompt. The keeper types its own commands as they are.
func TestNativeInputNeverTypesACommand(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"!rm -rf build":                         " !rm -rf build",
		"/cost":                                 "\\/cost",
		"  /model opus":                         "  \\/model opus",
		"\t!echo":                               "    !echo",
		"\n/exit":                               "\\/exit",
		"!a\nb\nc\nd":                           " !a\nb\nc\nd",
		"/cost " + strings.Repeat("word ", 200): "\\/cost " + strings.Repeat("word ", 200),
		"#note, ?help and &job":                 "#note, ?help and &job",
		"Use the value arr[I":                   "Use the value arr[I ",
		"Use the value arr[O":                   "Use the value arr[O ",
		"Fix the build.":                        "Fix the build.",
		"col1\tcol2":                            "col1    col2",
		"first\nsecond\n\n":                     "first\nsecond",
		"bell\x07 and escape\x1b":               "bell and escape",
	} {
		if got := string(newNativePrompt(text).input()); got != "\x1b[200~"+want+"\x1b[201~" {
			t.Errorf("The keeper types %q as %q, want %q.", text, got, want)
		}
	}
	if got := newNativePrompt(" \x1b\n").input(); got != nil {
		t.Errorf("The keeper types an empty message as %q.", got)
	}
	if got := string(nativeCommand("/exit")); got != "/exit" {
		t.Errorf("The keeper types the command /exit as %q.", got)
	}
}

// TestNativeQueuedPromptsFollowTheProgram checks contradiction 5 of issue 1913. The pinned program
// queues a prompt that arrives during a turn, fires UserPromptSubmit at once, and runs the turn on.
// Without a later tool call the text runs as a turn of its own after the Stop, with a second Stop
// and no second UserPromptSubmit. A tool call delivers it inside the turn, and one Stop follows.
func TestNativeQueuedPromptsFollowTheProgram(t *testing.T) {
	t.Parallel()
	outcomes := func(f *transcriptReviewFixture) (ends []*linkv1.TurnEnded, prompts []string) {
		for _, event := range f.events {
			if end := event.GetTurnEnded(); end != nil {
				ends = append(ends, end)
			}
			if text := event.GetThreadOutput().GetOwnerPrompt(); text != "" {
				prompts = append(prompts, text)
			}
		}
		return ends, prompts
	}
	start := func(t *testing.T) (*transcriptReviewFixture, *nativeTurn) {
		f := newTranscriptReviewFixture(t)
		keeper := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt."}
		keeperReturned(t, keeper)
		f.nativeSession.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(keeper))
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Typed by the owner during the turn."`)
		if ends, _ := outcomes(f); f.nativeSession.turn != keeper || keeper.cancelled || len(ends) != 0 {
			t.Fatalf("A prompt that the program queued ended the running turn: %v.", ends)
		}
		return f, keeper
	}

	t.Run("a turn of its own", func(t *testing.T) {
		t.Parallel()
		f, _ := start(t)
		s := f.nativeSession
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The keeper's answer."`)
		f.flushTranscriptEnd(true)
		queued := s.turn
		if queued == nil || !queued.owned() || queued.text != "Typed by the owner during the turn." {
			t.Fatalf("The queued prompt did not become the owner's turn after the Stop: %+v.", queued)
		}
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer."`)
		f.flushTranscriptEnd(true)
		ends, prompts := outcomes(f)
		if s.turn != nil || len(ends) != 2 || ends[0].GetTurn() != 7 || ends[0].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED ||
			ends[1].GetTurn() != 0 || ends[1].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED ||
			len(prompts) != 1 || prompts[0] != "Typed by the owner during the turn." {
			t.Fatalf("The two turns ended as %v with the owner's prompts %q.", ends, prompts)
		}
	})

	t.Run("delivered inside the turn", func(t *testing.T) {
		t.Parallel()
		f, _ := start(t)
		s := f.nativeSession
		f.append(t, `{"type":"attachment","uuid":"q1","attachment":{"type":"queued_command","prompt":"Typed by the owner during the turn."}}`)
		f.pollTranscript()
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The keeper's answer."`)
		f.flushTranscriptEnd(true)
		ends, prompts := outcomes(f)
		if s.turn != nil || len(ends) != 1 || ends[0].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || len(prompts) != 0 {
			t.Fatalf("A prompt delivered inside the turn made a turn: open %+v, ends %v, prompts %q.", s.turn, ends, prompts)
		}
	})

	t.Run("the keeper's own prompt", func(t *testing.T) {
		t.Parallel()
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		f.l.startAbort = make(chan struct{})
		waiting := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		s.turn = waiting
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner typed first."`)
		if s.queued != waiting || !waiting.displaced {
			t.Fatalf("The keeper's prompt does not wait behind the owner's turn: %+v.", s.queued)
		}
		keeperReturned(t, waiting)
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":`+keeperPrompt(waiting))
		if ends, _ := outcomes(f); len(ends) != 0 || !waiting.submitted || s.turn == waiting {
			t.Fatalf("The keeper's queued prompt ended the owner's turn: %v.", ends)
		}
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer."`)
		f.flushTranscriptEnd(true)
		if s.turn != waiting {
			t.Fatalf("The keeper's queued prompt is not the turn after the owner's Stop: %+v.", s.turn)
		}
		// The owner's Stop is no receipt: the server's prompt has begun only when the transcript
		// names it under its own prompt identifier (issue 1994).
		began := func() bool {
			for _, event := range f.events {
				if event.GetMessageDelivered().GetItem() == 9 &&
					event.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
					return true
				}
			}
			return false
		}
		if began() {
			t.Fatal("The owner's Stop reported the server's queued prompt as begun.")
		}
		f.append(t, `{"type":"user","uuid":"q9","promptId":"p9","promptSource":"queued","message":{"content":`+keeperPrompt(waiting)+`}}`)
		f.pollTranscript()
		if !began() || waiting.promptID != "p9" {
			t.Fatalf("The transcript's record of the server's prompt did not begin it: identifier %q.", waiting.promptID)
		}
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The keeper's answer.","prompt_id":"p9"`)
		f.flushTranscriptEnd(true)
		ends, _ := outcomes(f)
		if s.turn != nil || len(ends) != 2 || ends[1].GetTurn() != 9 || ends[1].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			t.Fatalf("The keeper's queued turn ended as %v.", ends)
		}
	})
}

// TestInteractiveKeeperTypesMessagesInTheProgramsForms checks contradictions 1 and 7 of issue 1913
// end to end with the stand-in program, which follows the pinned program: a message that begins
// with / or ! reaches the program as a prompt and runs no command, and a long message, which the
// program reports wrapped in <pasted_content>, begins and ends the keeper's turn as a short one does.
func TestInteractiveKeeperTypesMessagesInTheProgramsForms(t *testing.T) {
	t.Parallel()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.toolsSocket = shortRunnerSocket(t)
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "Say hello"
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	waitRow(t, f, "the goal's TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 })
	for i, text := range []string{"/cost", "line 1\nline 2\nline 3\nline 4", " !echo from a message"} {
		number := uint64(i + 2)
		f.prompt(t, runnerStart, number, text).require(t, runnerDone)
		end := waitRow(t, f, "the end of the message's turn", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == number }).GetTurnEnded()
		if end.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			t.Fatalf("The turn of %q ended as %v.", text, end)
		}
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}

func TestNativeReceiptPreservesTheProgramsPromptText(t *testing.T) {
	t.Parallel()
	wrap := func(text string) string {
		return "\n\n<pasted_content id=\"c701\">\n" + text + "\n</pasted_content id=\"c701\">\n"
	}
	for _, tc := range []struct {
		name, typed, reported string
		want                  bool
	}{
		{"ordinary backslash", `Read src\notes.`, `Read src\notes.`, true},
		{"missing backslash", `Read src\notes.`, `Read srcnotes.`, false},
		{"ordinary angle bracket", `Read <\notes>.`, `Read <notes>.`, false},
		{"leading space", " !echo example", "!echo example", false},
		{"short trailing space", " !echo example \u00a0", " !echo example", true},
		{"literal wrapper tags", `Keep <pasted_content> and </PASTED-CONTENT>.`, `Keep <\pasted_content> and <\/PASTED-CONTENT>.`, true},
		{"literal tag already escaped", `Keep <\pasted_content>.`, `Keep <\pasted_content>.`, true},
		{"missing tag escape", `Keep <pasted_content>.`, `Keep <pasted_content>.`, false},
		{"wrapped text", "one\ntwo\nthree\n <pasted_content> ", wrap("one\ntwo\nthree\n <\\pasted_content> "), true},
		{"wrapper keeps the body's space", "one\ntwo\nthree\nfour ", wrap("one\ntwo\nthree\nfour"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := nativeSamePrompt(tc.reported, tc.typed); got != tc.want {
				t.Fatalf("Matching %q to %q gave %t, want %t.", tc.reported, tc.typed, got, tc.want)
			}
		})
	}
}
