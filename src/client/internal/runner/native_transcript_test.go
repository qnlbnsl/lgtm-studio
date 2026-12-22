package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestNativeTranscriptClearFollowsNewFile(t *testing.T) {
	t.Parallel()
	const oldID = "f02739e4-93f5-4219-8dac-16950f349fe0"
	const newID = "0b0c1a52-7a43-4c57-9d0e-3f4c5f1f2a77"
	var events []*linkv1.Event
	s, home := nativeTranscriptChangeFixture(t, oldID, &events)
	folder := filepath.Join(home, "projects", "checkout")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, newID+".jsonl")
	hook := func(fields map[string]string) {
		fields["session_id"], fields["transcript_path"] = newID, path
		line, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		signal, ok := claudeNativeSignal(line)
		if !ok {
			t.Fatal("The fixture hook could not be read.")
		}
		s.readTranscriptHook(line, signal)
	}
	hook(map[string]string{"hook_event_name": "SessionStart", "source": "clear"})
	hook(map[string]string{"hook_event_name": "SessionStart", "source": "compact"})
	hook(map[string]string{"hook_event_name": "UserPromptSubmit", "prompt": "New conversation"})
	data := `{"type":"user","sessionId":"` + newID + `","message":{"content":"New conversation"}}
{"type":"assistant","sessionId":"` + newID + `","message":{"content":"Text from the new file"}}
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s.pollTranscript()
	s.pollTranscript()
	hook(map[string]string{"hook_event_name": "Stop"})
	s.flushTranscriptEnd(true)
	var starts int
	var answer strings.Builder
	for _, event := range events {
		if started := event.GetAgentStarted(); started.GetSessionId() == newID {
			starts++
		}
		answer.WriteString(event.GetThreadOutput().GetText().GetText())
	}
	if starts != 1 || answer.String() != "Text from the new file" {
		t.Fatalf("The clear produced %d session reports and text %q.", starts, answer.String())
	}
}

func TestNativeTranscriptReportsOneOwnerShellTurn(t *testing.T) {
	t.Parallel()
	const session = "f02739e4-93f5-4219-8dac-16950f349fe0"
	var events []*linkv1.Event
	s, home := nativeTranscriptChangeFixture(t, session, &events)
	data := `{"type":"user","promptId":"shell","rowSource":"local","message":{"content":"<bash-input>printf example</bash-input>"}}
{"type":"user","promptId":"shell","rowSource":"local","message":{"content":"<bash-stdout>example</bash-stdout><bash-stderr></bash-stderr>"}}
{"type":"user","message":{"content":[{"type":"text","text":"<bash-input>printf example</bash-input>"},{"type":"text","text":"<bash-stdout>example</bash-stdout>"}]}}
{"type":"assistant","message":{"content":"The shell completed."}}
`
	if err := os.WriteFile(filepath.Join(home, "session.jsonl"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s.pollTranscript()
	s.pollTranscript()
	s.readTranscriptHook([]byte(`{"last_assistant_message":"The shell completed."}`), nativeSignal{kind: nativeSignalIdle, session: session})
	s.flushTranscriptEnd(true)
	var prompts []string
	var answer strings.Builder
	var ended bool
	for _, event := range events {
		output := event.GetThreadOutput()
		if prompt := output.GetOwnerPrompt(); prompt != "" {
			prompts = append(prompts, prompt)
		}
		answer.WriteString(output.GetText().GetText())
		ended = ended || event.GetTurnEnded().GetTerminalTurnId() != ""
	}
	if len(prompts) != 1 || prompts[0] != "!printf example" || answer.String() != "The shell completed." || !ended {
		t.Fatalf("The shell turn reported prompts %q, answer %q and ended %t.", prompts, answer.String(), ended)
	}
}

func nativeTranscriptChangeFixture(t *testing.T, session string, events *[]*linkv1.Event) (*nativeSession, string) {
	t.Helper()
	home := t.TempDir()
	filter := keeperFilter{}
	r := &Runner{ctx: t.Context(), opts: Options{Filter: filter.outputFilter(), Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
		*events = append(*events, event)
		return 1, nil
	}}}
	l := &lead{startNumber: make(chan struct{}), startAbort: make(chan struct{}), agent: "agent", id: "start", run: "run"}
	close(l.startNumber)
	return &nativeSession{r: r, l: l, id: session, transcript: &nativeTranscript{
		tail: nativeTranscriptTail{home: home, path: "session.jsonl"}, status: filepath.Join(home, "status"),
	}}, home
}

func TestNativeTranscriptTail(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	contents, err := os.ReadFile("testdata/interactive/claude/native-transcript.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	reader := nativeTranscriptTail{path: path}
	var records []nativeTranscriptRecord
	read := func() { reader.read(func(record nativeTranscriptRecord) { records = append(records, record) }) }
	write := func(path string, value []byte) {
		t.Helper()
		if err := os.WriteFile(path, value, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read()
	write(path, contents[:len(contents)-5])
	read()
	if len(records) != 6 {
		t.Fatalf("A partial line and a broken line should be held and skipped. Got %d complete records.", len(records))
	}
	write(path, contents)
	read()
	if len(records) != 7 || records[6].Kind != "system" {
		t.Fatalf("The completed line should be read once. Got %d records.", len(records))
	}
	replacement := filepath.Join(dir, "replacement")
	write(replacement, append(append([]byte{}, contents...), []byte("{\"type\":\"system\",\"uuid\":\"replacement\"}\n")...))
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	read()
	if len(records) != 8 || records[7].ID != "replacement" {
		t.Fatalf("The replacement should supply only its new record. Got %d records.", len(records))
	}
	// The same file is cut short and grows again: the kept records are not read a second time.
	kept := contents[:bytes.IndexByte(contents, '\n')+1]
	write(path, append(append([]byte{}, kept...), []byte("{\"type\":\"system\",\"uuid\":\"after-the-cut\"}\n")...))
	read()
	if len(records) != 9 || records[8].ID != "after-the-cut" {
		t.Fatalf("The shortened file should supply only its new record. Got %d records.", len(records))
	}
}

// A program that changes its session identifier in its terminal keeps its turns. The hooks still
// order them, and the Stop hook supplies the answer that the bound transcript does not hold.
func TestNativeTranscriptKeepsTurnsOfAnotherSessionIdentifier(t *testing.T) {
	t.Parallel()
	var events []*linkv1.Event
	filter := keeperFilter{}
	filter.handoff([]string{"fixture-secret"})
	r := &Runner{ctx: t.Context(), opts: Options{Filter: filter.outputFilter(), Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
		events = append(events, event)
		return 1, nil
	}}}
	l := &lead{startNumber: make(chan struct{}), startAbort: make(chan struct{})}
	close(l.startNumber)
	home := t.TempDir()
	s := &nativeSession{r: r, l: l, id: "f02739e4-93f5-4219-8dac-16950f349fe0", transcript: &nativeTranscript{
		tail: nativeTranscriptTail{home: home, path: "session.jsonl"}, status: filepath.Join(home, "status"),
	}}
	for _, text := range []string{
		`"hook_event_name":"UserPromptSubmit","prompt":"Continue after the clear."`,
		`"hook_event_name":"Stop","last_assistant_message":"The new session answered."`,
	} {
		data := []byte(`{"session_id":"0b0c1a52-7a43-4c57-9d0e-3f4c5f1f2a77",` + text + `}`)
		signal, ok := claudeNativeSignal(data)
		if !ok {
			t.Fatalf("Invalid test hook %s", text)
		}
		s.readTranscriptHook(data, signal)
	}
	s.flushTranscriptEnd(true)
	var turn, answer string
	ended := false
	for _, event := range events {
		if output := event.GetThreadOutput(); output.GetOwnerPrompt() == "Continue after the clear." {
			turn = output.GetTerminalTurnId()
		} else if turn != "" && output.GetTerminalTurnId() == turn {
			answer += output.GetText().GetText()
		}
		if end := event.GetTurnEnded(); end != nil {
			ended = turn != "" && end.GetTerminalTurnId() == turn && end.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
		}
	}
	if turn == "" || answer != "The new session answered." || !ended {
		t.Fatalf("The turn of the other session identifier should open, answer and end. Got turn %q, answer %q, ended %v.", turn, answer, ended)
	}
}

func TestNativeTranscriptReportsOwnerTurn(t *testing.T) {
	t.Parallel()
	events := nativeTranscriptTestEvents(t)
	if !events.owner || !events.answer || !events.tool || !events.result || !events.note || !events.usage ||
		!events.context || !events.choices || !events.progress || !events.failed {
		t.Fatalf("The transcript should report the owner, output, usage, context, choices, progress and failure. Got %+v.", events)
	}
}

type nativeTranscriptTestObservations struct {
	owner, answer, tool, result, note, usage, context, choices, progress, failed bool
}

// These use the same event callback as the keeper. Only the transcript and hook files stand in for the program.
func nativeTranscriptTestEvents(t *testing.T) nativeTranscriptTestObservations {
	t.Helper()
	var got nativeTranscriptTestObservations
	fixture, err := os.ReadFile("testdata/interactive/claude/native-transcript.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var events []*linkv1.Event
	replayNativeTranscriptForTest(t, fixture, func(event *linkv1.Event) { events = append(events, event) })
	owner := ""
	for _, event := range events {
		if message := event.GetThreadOutput(); message != nil {
			if message.GetOwnerPrompt() == "Explain the fixture." {
				owner = message.GetTerminalTurnId()
				got.owner = owner != ""
			}
			if message.GetInteractiveProgress() {
				got.progress = got.progress || (owner != "" && owner == message.GetTerminalTurnId())
				got.choices = got.choices || message.GetObservedModelId() == "claude-sonnet-4-6" &&
					message.GetObservedEffortId() == "high" && message.GetObservedModeId() == "plan"
			}
			if owner == "" || message.GetTerminalTurnId() != owner {
				continue
			}
			got.answer = got.answer || message.GetText().GetText() == "The sample is ready."
			got.tool = got.tool || message.GetTool().GetTitle() == "Read" &&
				message.GetTool().GetStatus() == linkv1.ToolStatus_TOOL_STATUS_COMPLETED
			got.result = got.result || message.GetToolOutput().GetText() == "masked: [redacted]"
			got.note = got.note || message.GetNote().GetKind() == linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED
		}
		if end := event.GetTurnEnded(); end != nil {
			got.usage = got.usage || owner != "" && end.GetTerminalTurnId() == owner &&
				end.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED && len(end.GetUsage()) == 1 &&
				end.GetUsage()[0].GetInputTokens() == 17 && end.GetUsage()[0].GetOutputTokens() == 5
			got.failed = got.failed || end.GetTerminalTurnId() != owner && end.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FAILED
		}
		got.context = got.context || event.GetContextObserved().GetUsedTokens() == 25 && event.GetContextObserved().GetWindowTokens() == 200000
	}
	return got
}

func replayNativeTranscriptForTest(t *testing.T, fixture []byte, emit func(*linkv1.Event)) {
	t.Helper()
	replayNativeTranscript(t, fixture, emit)
}
