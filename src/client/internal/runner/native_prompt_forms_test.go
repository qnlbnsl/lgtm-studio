package runner

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The prompts below are what the pinned program 2.1.331 reported in UserPromptSubmit for the texts
// that the real-program check typed (scripts/real-program-check, checks prompt_edge and
// command_forms; docs/research/2026-12-05-real-claude-code-findings.md, question 8).
var realProgramPrompts = []struct {
	name, typed, reported string
}{
	{"a paste of four lines", "line 1\nline 2\nline 3\nline 4",
		"\n\n<pasted_content id=\"c701\">\nline 1\nline 2\nline 3\nline 4\n</pasted_content id=\"c701\">\n"},
	{"a line of 900 characters written at once", strings.TrimSpace(strings.Repeat("word ", 180)),
		"\n\n<pasted_content id=\"c701\">\n" + strings.TrimSpace(strings.Repeat("word ", 180)) + "\n</pasted_content id=\"c701\">\n"},
	{"a paste of three lines with tabs", "first line\n\tsecond line begins with a tab\nthird\tline holds a tab",
		"first line\n    second line begins with a tab\nthird    line holds a tab"},
	{"a paste with white space at its ends", "  two leading spaces\nand a line\n\n\ntwo empty lines above, spaces after   ",
		"\n\n<pasted_content id=\"c701\">\n  two leading spaces\nand a line\n\n\ntwo empty lines above, spaces after   \n</pasted_content id=\"c701\">\n"},
	{"a typed line with a tab, which the keeper types as four spaces", "col1\tcol2 a typed tab", "col1    col2 a typed tab"},
	{"a text that begins with ! in four lines", "!echo four > four.txt\nline two\nline three\nline four",
		"\n\n<pasted_content id=\"9271\">\nMessage:\n!echo four > four.txt\nline two\nline three\nline four\n</pasted_content id=\"9271\">\n"},
	{"a text of one line that begins with /", "/cost", "Message:\n/cost"},
}

// TestNativePromptOfTheKeeperInTheProgramsForms checks contradiction 1 of issue 1913: the keeper
// recognises its own prompt in each form that the pinned program reports, and a prompt of the owner
// is stored without the wrapper of pasted text.
func TestNativePromptOfTheKeeperInTheProgramsForms(t *testing.T) {
	for _, tc := range realProgramPrompts {
		if !samePrompt(tc.typed, tc.reported) {
			t.Errorf("The keeper did not recognise its prompt, %s, as %q.", tc.name, tc.reported)
		}
	}
	if samePrompt("line 1\nline 2\nline 3\nline 4", realProgramPrompts[1].reported) {
		t.Error("The keeper took another wrapped prompt for its own.")
	}
	if got := ownerPromptText(realProgramPrompts[0].reported); got != "line 1\nline 2\nline 3\nline 4" {
		t.Errorf("The owner's wrapped prompt is stored as %q.", got)
	}
	mixed := "look at this\n\n<pasted_content id=\"aca4\">\nrow 1\nrow 2\nrow 3\nrow 4\n</pasted_content id=\"aca4\">\n"
	if got := ownerPromptText(mixed); got != "look at this\n\nrow 1\nrow 2\nrow 3\nrow 4" {
		t.Errorf("The owner's prompt with a paste inside is stored as %q.", got)
	}

	// The keeper's long prompt begins and ends its turn as a short prompt does.
	f := newTranscriptReviewFixture(t)
	s := f.nativeSession
	keeper := &nativeTurn{t: newRunnerTurn(4), text: realProgramPrompts[0].typed, typing: true}
	s.turn = keeper
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"\n\n<pasted_content id=\"c701\">\nline 1\nline 2\nline 3\nline 4\n</pasted_content id=\"c701\">\n"`)
	if s.turn != keeper || !keeper.submitted || s.queued != nil {
		t.Fatalf("The keeper's long prompt did not begin its turn: the open turn is %+v.", s.turn)
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The answer."`)
	f.flushTranscriptEnd(true)
	if s.turn != nil || len(f.events) == 0 || f.events[len(f.events)-1].GetTurnEnded().GetTurn() != 4 {
		t.Fatalf("The keeper's long prompt did not end its turn: the open turn is %+v.", s.turn)
	}

	// The owner's wrapped prompt opens the owner's turn with the text inside the wrapper.
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"\n\n<pasted_content id=\"c701\">\nrow 1\nrow 2\nrow 3\nrow 4\n</pasted_content id=\"c701\">\n"`)
	var stored string
	for _, event := range f.events {
		if text := event.GetThreadOutput().GetOwnerPrompt(); text != "" {
			stored = text
		}
	}
	if stored != "row 1\nrow 2\nrow 3\nrow 4" {
		t.Fatalf("The owner's wrapped prompt was reported as %q.", stored)
	}
}

// TestNativeInputNeverTypesACommand checks contradiction 7 of issue 1913: the keeper types no
// message in a form that the program runs as a shell command or as a command of its own. The pinned
// program runs a text that begins with ! or / also after a leading space or line break, and also
// when it is pasted; a fixed first line makes it an ordinary prompt. A command that the keeper sends
// on purpose is typed as it is.
func TestNativeInputNeverTypesACommand(t *testing.T) {
	for _, text := range []string{"!rm -rf build", "/cost", "  /model opus", "\t!echo", "\n/exit", "!a\nb\nc\nd"} {
		got := string(nativeInput(text))
		if !strings.HasPrefix(got, "\x1b[200~"+nativeCommandLine+"\n") || !strings.HasSuffix(got, "\x1b[201~") {
			t.Errorf("The keeper types %q as %q.", text, got)
		}
	}
	for text, want := range map[string]string{
		"Fix the build.":          "Fix the build.",
		"a/b and !c":              "a/b and !c",
		"col1\tcol2":              "col1    col2",
		"first\nsecond\n\n":       "\x1b[200~first\nsecond\x1b[201~",
		"# a line with a hash":    "# a line with a hash",
		"@notes.txt read this":    "@notes.txt read this",
		"bell\x07 and escape\x1b": "bell and escape",
	} {
		if got := string(nativeInput(text)); got != want {
			t.Errorf("The keeper types %q as %q, want %q.", text, got, want)
		}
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
		keeper := &nativeTurn{t: newRunnerTurn(7), text: "The server's prompt.", typing: true}
		f.nativeSession.turn = keeper
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The server's prompt."`)
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Typed by the owner during the turn."`)
		if ends, _ := outcomes(f); f.nativeSession.turn != keeper || keeper.cancelled || len(ends) != 0 {
			t.Fatalf("A prompt that the program queued ended the running turn: %v.", ends)
		}
		return f, keeper
	}

	t.Run("a turn of its own", func(t *testing.T) {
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
		f, _ := start(t)
		s := f.nativeSession
		s.deliveredInTurn()
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The keeper's answer."`)
		f.flushTranscriptEnd(true)
		ends, prompts := outcomes(f)
		if s.turn != nil || len(ends) != 1 || ends[0].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || len(prompts) != 0 {
			t.Fatalf("A prompt delivered inside the turn made a turn: open %+v, ends %v, prompts %q.", s.turn, ends, prompts)
		}
	})

	t.Run("the keeper's own prompt", func(t *testing.T) {
		f := newTranscriptReviewFixture(t)
		s := f.nativeSession
		f.l.startAbort = make(chan struct{})
		waiting := &nativeTurn{t: newRunnerTurn(9), text: "The server's prompt.", typing: true}
		s.turn = waiting
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The owner typed first."`)
		if s.queued != waiting || !waiting.displaced {
			t.Fatalf("The keeper's prompt does not wait behind the owner's turn: %+v.", s.queued)
		}
		f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"The server's prompt."`)
		if ends, _ := outcomes(f); len(ends) != 0 || !waiting.submitted || s.turn == waiting {
			t.Fatalf("The keeper's queued prompt ended the owner's turn: %v.", ends)
		}
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The owner's answer."`)
		f.flushTranscriptEnd(true)
		if s.turn != waiting {
			t.Fatalf("The keeper's queued prompt is not the turn after the owner's Stop: %+v.", s.turn)
		}
		began := false
		for _, event := range f.events {
			began = began || event.GetMessageDelivered().GetItem() == 9 &&
				event.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN
		}
		f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The keeper's answer."`)
		f.flushTranscriptEnd(true)
		ends, _ := outcomes(f)
		if !began || s.turn != nil || len(ends) != 2 || ends[1].GetTurn() != 9 || ends[1].GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			t.Fatalf("The keeper's queued turn began %v and ended as %v.", began, ends)
		}
	})
}

// TestInteractiveKeeperTypesMessagesInTheProgramsForms checks contradictions 1 and 7 of issue 1913
// end to end with the stand-in program, which follows the pinned program: a message that begins
// with / or ! reaches the program as a prompt and runs no command, and a long message, which the
// program reports wrapped in <pasted_content>, begins and ends the keeper's turn as a short one does.
func TestInteractiveKeeperTypesMessagesInTheProgramsForms(t *testing.T) {
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive mode is proven on Linux only")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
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
