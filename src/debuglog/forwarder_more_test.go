package debuglog

import (
	"strings"
	"testing"
	"time"
)

func TestSourcesKeepOneSequenceAcrossStreams(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	for _, s := range []string{"stdout", "stderr", "runtime_error", "stdout"} {
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: RandomID(), Message: s, Final: true, Level: "info", Stream: s})
	}
	batch := f.Batch(time.Now())
	for i, q := range batch {
		if q.Record.Sequence != uint64(i+1) {
			t.Fatalf("duplicate process sequence: %v", q.Record)
		}
	}
}
func TestLateSecretAcrossRecordBoundary(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	message := strings.Repeat("x", 11996) + "a/b+=credential\n"
	f.Capture(Input{Process: pid, Component: "renderer", MessageID: sid, Message: message, Final: true, Level: "error", Stream: "console"})
	f.Register([]string{"a/b+=credential"})
	var out strings.Builder
	for _, q := range f.Batch(time.Now()) {
		out.WriteString(q.Record.Message)
	}
	if out.String() != strings.Repeat("x", 11996)+strings.Repeat("*", 15)+"\n" {
		t.Fatal("late secret was lost or leaked", out.Len())
	}
}

func TestUnicodeAtFinalFragment(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	text := strings.Repeat("λ", 49152)
	f.Capture(Input{Process: pid, Component: "renderer", MessageID: sid, Message: text, Final: true, Level: "info", Stream: "console"})
	var got strings.Builder
	for _, q := range f.Batch(time.Now()) {
		got.WriteString(q.Record.Message)
	}
	if got.String() != text {
		t.Fatal("Unicode final fragment changed")
	}
}

func TestScreeningLimitsFailClosed(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Capture(Input{Process: pid, Component: "desktop", MessageID: sid, Message: "unsent output", Final: true, Stream: "stdout", Level: "info"})
	f.Register([]string{strings.Repeat("x", 16385)})
	s := f.Stats()
	if !s.Disabled || s.Records != 0 || s.ScreeningFailures != 1 || s.Drops.Screening.Fragments != 1 {
		t.Fatal(s)
	}
}
func TestDiscardedMessageCannotBeRescreenedAsWhole(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Capture(Input{Process: pid, Component: "desktop", MessageID: sid, Message: strings.Repeat("x", 30000) + "later-secret\n", Final: true, Stream: "stdout", Level: "info"})
	f.mu.Lock()
	f.remove(0, "capacity")
	f.mu.Unlock()
	f.Register([]string{"later-secret"})
	if len(f.Batch(time.Now())) != 0 {
		t.Fatal("sent a partial message with a changed secret registry")
	}
}

func TestShortSecretsDoNotExpandTransientOutput(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"a"})
	text := strings.Repeat("a", 128<<10)
	f.Capture(Input{Process: pid, Component: "desktop", MessageID: sid, Message: text, Final: true, Stream: "stdout", Level: "info"})
	n := 0
	for _, q := range f.Batch(time.Now()) {
		n += len(q.Record.Message)
	}
	if n > len(text) {
		t.Fatalf("redaction expanded a bounded input to %d bytes", n)
	}
}

func TestExpiredRedactionHoldbackCountsInputLoss(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"synthetic-password"})
	f.Capture(Input{Component: "desktop", Process: pid, MessageID: sid, Message: "synthetic-", Final: false})
	f.Expire(time.Now().Add(61 * time.Second))
	s := f.Stats()
	if s.InputChunks != 1 || s.InputDropBytes != uint64(len("synthetic-")) {
		t.Fatalf("unaccounted expired input: %+v", s)
	}
}

func TestPipeDelayDoesNotRestartRetention(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	ticks, err := monotonicNanos()
	if err != nil {
		t.Fatal(err)
	}
	f.Capture(Input{Component: "desktop", Process: pid, MessageID: sid, Message: "delayed\n", Final: true, CapturedNS: ticks - uint64(59*time.Second)})
	f.Expire(time.Now().Add(2 * time.Second))
	if s := f.Stats(); s.Records != 0 || s.Drops.Age.Fragments != 1 {
		t.Fatalf("pipe delay restarted retention: %+v", s)
	}
	f.Capture(Input{Component: "desktop", Process: pid, MessageID: RandomID(), Message: "expired input\n", Final: true, CapturedNS: ticks - uint64(61*time.Second)})
	if s := f.Stats(); s.Records != 0 || s.InputChunks != 1 {
		t.Fatalf("admitted expired input: %+v", s)
	}
}
