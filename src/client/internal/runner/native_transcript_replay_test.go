package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func replayNativeTranscript(t *testing.T, fixture []byte, emit func(*linkv1.Event)) {
	t.Helper()
	const session = "f02739e4-93f5-4219-8dac-16950f349fe0"
	home := t.TempDir()
	path := "session.jsonl"
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, fixture)
	write("status", []byte(`{"session_id":"`+session+`","model":{"id":"claude-sonnet-4-6"},"effort":{"level":"high"},"context_window":{"total_input_tokens":21,"total_output_tokens":4,"context_window_size":200000}}`))
	filter := keeperFilter{}
	filter.handoff([]string{"fixture-secret"})
	r := &Runner{ctx: t.Context(), opts: Options{Filter: filter.outputFilter(), Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
		emit(event)
		return 1, nil
	}}}
	l := &lead{startNumber: make(chan struct{}), startAbort: make(chan struct{})}
	close(l.startNumber)
	s := &nativeSession{r: r, l: l, id: session, transcript: &nativeTranscript{
		tail: nativeTranscriptTail{home: home, path: path}, status: filepath.Join(home, "status"),
	}}
	hook := func(text string) {
		t.Helper()
		data := []byte(`{"session_id":"` + session + `",` + text + `}`)
		signal, ok := claudeNativeSignal(data)
		if !ok {
			t.Fatalf("Invalid test hook %s", text)
		}
		s.readTranscriptHook(data, signal)
	}
	hook(`"hook_event_name":"UserPromptSubmit","prompt":"Explain the fixture.","model":"claude-sonnet-4-6","permission_mode":"plan","effort":{"level":"high"}`)
	hook(`"hook_event_name":"Stop","last_assistant_message":"The sample is ready."`)
	s.pollTranscript()
	s.flushTranscriptEnd(true)
	hook(`"hook_event_name":"UserPromptSubmit","prompt":"Try again."`)
	hook(`"hook_event_name":"StopFailure","error":"invalid_request","last_assistant_message":"The request failed."`)
	s.flushTranscriptEnd(true)
}
