package diagnostics

import (
	"log/slog"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestOneSamplePerApprovedRequest(t *testing.T) {
	var r Request
	if r.Sample(true, 7, false) != nil {
		t.Fatal("unsolicited sample")
	}
	r = 3
	if r.Sample(false, 7, false) != nil || r.Sample(true, 7, false) != nil {
		t.Fatal("unapproved request survived")
	}
	r = 4
	sample := r.Sample(true, 7, true)
	if sample.GetGeneration() != 4 || sample.GetLastSentEvent() != 7 || !sample.GetReplayHeld() || sample.GetGoroutines() == 0 {
		t.Fatal("missing diagnostic counters")
	}
	if r.Sample(true, 7, true) != nil {
		t.Fatal("capture continued without a new request")
	}
}

func TestSampleCannotCarrySecretText(t *testing.T) {
	fields := (&linkv1.RunnerDiagnostic{}).ProtoReflect().Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		if field.Name() == "logs" && field.IsList() && field.Message().FullName() == "lgtm.v1.DiagnosticLog" {
			continue
		}
		switch field.Kind() {
		case protoreflect.Uint64Kind, protoreflect.Uint32Kind, protoreflect.BoolKind:
		default:
			t.Errorf("unexpected diagnostic payload %s", field.Name())
		}
		if field.IsList() && field.Name() != "logs" {
			t.Errorf("unbounded field %s", field.Name())
		}
	}
}

func TestScreenedCommandAndWarning(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	var b Buffer
	logger := slog.New(b.Handler())
	logger.Error("before_capture")
	b.Request(7)
	logger.With("agent_id", id).Warn("link_disconnected", "code", "server_silent", "count", 3, "message", "private", "path", "/private")
	logger.Error("failed_check", "code", "/private", "agent_id", "private")
	logger.Warn("secret_event")
	b.Command(&linkv1.Command{Id: id, Attempt: 2, Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{Text: "private", AgentId: id, StartId: id, Turn: 8}}})
	b.Result(&linkv1.CommandResult{CommandId: id, Attempt: 2, Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED})
	sample := &linkv1.RunnerDiagnostic{Generation: 7}
	b.Attach(sample, func(text string) bool { return text == "secret_event" })
	if len(sample.Logs) != 4 || sample.Dropped != 1 || strings.Contains(sample.String(), "private") || strings.Contains(sample.String(), "secret_event") {
		t.Fatal("unfiltered or missing events")
	}
	if sample.Logs[0].Code != "server_silent" || sample.Logs[0].GetCount() != 3 || sample.Logs[1].Level != "error" {
		t.Fatal("missing log fields")
	}
	result := sample.Logs[3]
	if result.Code != "failed" || result.CommandId != id || result.AgentId != id || result.StartId != id || result.Item != 8 || result.Attempt != 2 {
		t.Fatal("lost failed command identity")
	}
	for range 70 {
		logger.Warn("queue_full")
	}
	next := &linkv1.RunnerDiagnostic{Generation: 7}
	b.Attach(next, func(string) bool { return false })
	if len(next.Logs) != 64 || next.Dropped != 6 {
		t.Fatal("unbounded queue")
	}
	logger.Warn("old_capture")
	b.Request(8)
	next = &linkv1.RunnerDiagnostic{Generation: 8}
	b.Attach(next, func(string) bool { return false })
	if len(next.Logs) != 0 {
		t.Fatal("old generation leaked")
	}
}
