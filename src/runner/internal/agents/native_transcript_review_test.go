package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type transcriptReviewFixture struct {
	*nativeSession
	path   string
	events []*linkv1.Event
}

func newTranscriptReviewFixture(t *testing.T) *transcriptReviewFixture {
	t.Helper()
	f := &transcriptReviewFixture{path: filepath.Join(t.TempDir(), "session.jsonl")}
	filter := keeperFilter{}
	filter.handoff([]string{"fixture-secret"})
	r := &Runner{ctx: t.Context(), opts: Options{Filter: filter.outputFilter(), Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
		f.events = append(f.events, event)
		return 1, nil
	}}}
	l := &lead{startNumber: make(chan struct{})}
	close(l.startNumber)
	f.nativeSession = &nativeSession{r: r, l: l, id: "fixture", transcript: &nativeTranscript{
		tail: nativeTranscriptTail{path: f.path},
	}}
	return f
}

func (f *transcriptReviewFixture) hook(t *testing.T, fields string) {
	t.Helper()
	data := []byte(`{"session_id":"fixture",` + fields + `}`)
	signal, ok := claudeNativeSignal(data)
	if !ok {
		t.Fatalf("Invalid hook fixture %s.", fields)
	}
	f.readTranscriptHook(data, signal)
}

func (f *transcriptReviewFixture) append(t *testing.T, lines string) {
	t.Helper()
	file, err := os.OpenFile(f.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(lines + "\n")
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("The transcript fixture could not append a record. %v %v", err, closeErr)
	}
}

func (f *transcriptReviewFixture) answer(id string) string {
	var answer strings.Builder
	for _, event := range f.events {
		output := event.GetThreadOutput()
		if output.GetTerminalTurnId() == id {
			answer.WriteString(output.GetText().GetText())
		}
	}
	return answer.String()
}

func TestNativeTranscriptSkipsUnannouncedUserRecord(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.append(t, `{"type":"user","uuid":"before","message":{"content":"Internal context without a hook."}}`)
	f.pollTranscript()
	f.append(t, `{"type":"user","uuid":"prompt","message":{"content":"Check the transcript."}}
{"type":"assistant","uuid":"answer","message":{"content":[{"type":"text","text":"Read the final answer from the file."}]}}`)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	id := f.currentTranscriptTurn().transcript.terminalID
	if got := f.answer(id); got != "" {
		t.Fatalf("The possible boundary was consumed before the hold expired. Got %q.", got)
	}
	f.hook(t, `"hook_event_name":"Stop"`)
	f.transcript.end.at = time.Now().Add(-nativeTranscriptSettle)
	f.flushTranscriptEnd(false)
	if f.currentTranscriptTurn() == nil {
		t.Fatal("The stop closed the turn while the transcript was waiting on a possible boundary.")
	}
	f.transcript.heldSince = time.Now().Add(-nativeTranscriptPromptHold)
	f.pollTranscript()
	f.flushTranscriptEnd(true)
	if got := f.answer(id); got != "Read the final answer from the file." {
		t.Fatalf("The unannounced record swallowed the next turn's transcript. Got %q.", got)
	}
}

func TestNativeTranscriptUsesStopAnswerWhenFinalRecordIsLate(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	id := f.currentTranscriptTurn().transcript.terminalID
	f.append(t, `{"type":"user","uuid":"prompt","message":{"content":"Check the transcript."}}
{"type":"assistant","uuid":"early","message":{"content":[{"type":"text","text":"Earlier text."},{"type":"tool_use","id":"read","name":"Read"}]}}`)
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"The final answer."`)
	f.transcript.end.at = time.Now().Add(-3 * time.Second)
	f.flushTranscriptEnd(false)
	f.append(t, `{"type":"assistant","uuid":"late","message":{"content":[{"type":"text","text":"The final answer."}]}}
{"type":"user","uuid":"next","message":{"content":"Try again."}}`)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Try again."`)
	next := f.currentTranscriptTurn().transcript.terminalID
	f.hook(t, `"hook_event_name":"Stop"`)
	f.flushTranscriptEnd(true)
	if got := f.answer(id); got != "Earlier text.The final answer." {
		t.Fatalf("The earlier text and Stop answer must both be reported. Got %q.", got)
	}
	if got := f.answer(next); got != "" {
		t.Fatalf("The late record of the first answer must not appear in the next turn. Got %q.", got)
	}
}

type transcriptReviewScreen struct {
	ready *bool
}

func (s transcriptReviewScreen) Push(p []byte) string { return string(p) }
func (s transcriptReviewScreen) Flush() string        { return "" }
func (s transcriptReviewScreen) ScreenOutput(raw []byte, _ bool, _ string, _ int) (string, int, string, error) {
	if !*s.ready {
		return "", 0, "", ErrScreeningUnavailable
	}
	text := strings.ReplaceAll(string(raw), "fixture-secret", keeperRedacted)
	return text, len(raw), "", nil
}

func TestNativeTranscriptFlushRetriesPausedScreening(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	ready, refreshes := false, 0
	f.r.opts.Filter.NewText = func() TextStream { return transcriptReviewScreen{ready: &ready} }
	f.r.opts.Refresh = func() error {
		refreshes++
		if refreshes < 3 {
			return errors.New("The fixture screening is temporarily unavailable.")
		}
		ready = true
		return nil
	}
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	turn := f.currentTranscriptTurn()
	f.transcriptText(turn, "Token: fixture-secret.")
	f.hook(t, `"hook_event_name":"Stop"`)
	f.flushTranscriptEnd(true)
	if got := f.answer(turn.transcript.terminalID); got != "Token: [redacted]." {
		t.Fatalf("The flush must retry screening without leaking or losing the text. Got %q.", got)
	}
}

// A keeper keeps its reports while no client takes them. A tool call that meets a full queue waits
// for space for longer than the screening limit of a drain, and the agent goes on.
func TestNativeTranscriptDrainWaitsForQueueSpace(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.l.preparing, f.l.haltRead = true, make(chan struct{})
	space := make(chan struct{})
	var full atomic.Bool
	full.Store(true)
	emit := f.r.opts.Emit
	f.r.opts.Emit = func(ctx context.Context, event *linkv1.Event) (uint64, error) {
		if full.Load() && event.GetThreadOutput().GetTool() != nil {
			return 0, nil
		}
		return emit(ctx, event)
	}
	f.r.opts.SpaceAvailable = func() <-chan struct{} { return space }
	timer := time.AfterFunc(nativeTranscriptFlushLimit+300*time.Millisecond, func() {
		full.Store(false)
		close(space)
	})
	defer timer.Stop()
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	f.append(t, `{"type":"user","uuid":"prompt","message":{"content":"Check the transcript."}}
{"type":"assistant","uuid":"tool","message":{"content":[{"type":"tool_use","id":"shell","name":"Bash","input":{"command":"true"}}]}}`)
	f.pollTranscript()
	f.r.mu.Lock()
	reason := f.l.endReason
	f.r.mu.Unlock()
	reported := false
	for _, event := range f.events {
		reported = reported || event.GetThreadOutput().GetTool().GetTitle() == "Bash"
	}
	if reason != 0 || !reported {
		t.Fatalf("A full queue must hold the tool call without ending the agent. Got end reason %v and reported %v.", reason, reported)
	}
}

func TestNativeTranscriptScreensToolInputAndEditDiff(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	f.append(t, `{"type":"user","uuid":"prompt","message":{"content":"Check the transcript."}}
{"type":"assistant","uuid":"tools","message":{"content":[{"type":"tool_use","id":"shell","name":"Bash","input":{"command":"show fixture-secret"}},{"type":"tool_use","id":"edit","name":"Edit","input":{"file_path":"example.txt","old_string":"old\n","new_string":"fixture-secret\n"}}]}}`)
	f.pollTranscript()
	var command, edit, diff string
	for _, event := range f.events {
		output := event.GetThreadOutput()
		if tool := output.GetTool(); tool != nil {
			switch tool.GetKind() {
			case linkv1.ToolKind_TOOL_KIND_EXECUTE:
				command = tool.GetPreview()
			case linkv1.ToolKind_TOOL_KIND_EDIT:
				edit = tool.GetPreview()
			}
		}
		diff += output.GetToolOutput().GetText()
	}
	if command != "show [redacted]" || !strings.Contains(edit, "example.txt") ||
		!strings.Contains(edit, "+[redacted]") ||
		!strings.Contains(diff, "--- example.txt\n+++ example.txt\n@@ -1,1 +1,1 @@\n-old\n+[redacted]\n") {
		t.Fatalf("The input and edit must use the screened tool preview and unified diff. Got command %q, edit %q and diff %q.", command, edit, diff)
	}
}
