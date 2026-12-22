package debuglog

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

func TestProcessSourcesShareSessionAndScreenBeforeQueue(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"synthetic/+credential="})
	for _, component := range []string{"server", "client", "adapter", "agent", "database", "vault", "editor"} {
		text := strings.Repeat("ordinary λ\n", 9000) + "synthetic%2F%2Bcredential%3D\n"
		f.Capture(Input{Process: pid, Component: component, Agent: "agent-one", Start: "start-one", MessageID: RandomID(), Message: text, Final: true})
		var joined strings.Builder
		for {
			batch := f.Batch(time.Now())
			if len(batch) == 0 {
				break
			}
			for _, q := range batch {
				if q.Record.SessionId != sid || q.Record.Component == debugv1.Component_COMPONENT_DESKTOP || q.Record.Time == "" || q.Record.Correlation["agent_id"] != "agent-one" || len(q.Encoded) > RecordLimit {
					t.Fatalf("wrong envelope: %v", q.Record)
				}
				if strings.Contains(string(q.Encoded), "credential") {
					t.Fatal("secret reached shipping queue")
				}
				joined.WriteString(q.Record.Message)
			}
			f.AcceptAll(batch)
		}
		if want := strings.Repeat("ordinary λ\n", 9000) + "[REDACTED]\n"; joined.String() != want {
			t.Fatalf("%s: got %d bytes, want %d", component, joined.Len(), len(want))
		}
	}
}

func TestProcessSourcesKeepSplitSecretsSeparate(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"split-secret"})
	for j, part := range []string{"hello split-", "secret world"} {
		for i := range 2 {
			f.Capture(Input{Process: pid, Component: "adapter", Agent: fmt.Sprint(i), MessageID: fmt.Sprintf("%032x", i), Chunk: uint64(j), Message: part, Final: j == 1})
		}
	}
	f.Register([]string{"hello"})
	joined := map[string]string{}
	for _, q := range f.Batch(time.Now()) {
		joined[q.Record.Correlation["agent_id"]] += q.Record.Message
	}
	for _, agent := range []string{"0", "1"} {
		if joined[agent] != "***** [REDACTED] world" {
			t.Fatalf("agent %s lost interleaved screened output: %q", agent, joined[agent])
		}
	}

}

func TestProcessAdmissionDoesNotWaitForForwarder(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.mu.Lock()
	done := make(chan bool, 1)
	go func() {
		done <- f.TryCapture(Input{Process: pid, Component: "client", MessageID: sid, Message: "log", Final: true})
	}()
	select {
	case ok := <-done:
		if ok {
			t.Error("contended capture admitted")
		}
	case <-time.After(testtime.Prompt(t, 100*time.Millisecond)):
		t.Error("capture waited for shipping")
	}
	f.mu.Unlock()
}

func TestProcessSettingRequiresExplicitDestinationAndSharedSession(t *testing.T) {
	t.Parallel()
	lookup := func(k string) (string, bool) {
		v, ok := map[string]string{"LGTM_DEBUG_PIN": "sha256/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "LGTM_DEBUG_CREDENTIAL_FILE": "unused", "LGTM_DEBUG_SESSION": sid}[k]
		return v, ok
	}
	_, cfg, err := ProcessArgs([]string{"run"}, lookup)
	if err != nil || cfg != nil {
		t.Fatalf("supporting settings enabled shipping: %v %v", cfg, err)
	}
	args, cfg, err := ProcessArgs([]string{"run", "--debug=localhost:1234"}, lookup)
	if err != nil || cfg == nil || len(args) != 1 || args[0] != "run" || cfg.Session != sid {
		t.Fatalf("launch setting: %v %v %v", args, cfg, err)
	}
	for _, args := range [][]string{{"--debug=localhost:0"}, {"--debug=localhost:1", "--debug=localhost:2"}, {"--debug=localhost:1", "--debug-session=invalid"}} {
		if _, _, err := ProcessArgs(args, lookup); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestStructuredProcessOutputMasksJSONEscapedSecrets(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"quoted\"password\nvalue"})
	f.Capture(Input{Process: pid, Component: "server", MessageID: RandomID(), Message: `{"password":"quoted\"password\nvalue","message":"ordinary log"}`, Final: true})
	for _, q := range f.Batch(time.Now()) {
		if strings.Contains(string(q.Encoded), "quoted") {
			t.Fatal("structured logger escaping bypassed screening")
		}
	}
}

func TestProcessLargeRegistryDoesNotDelayCaller(t *testing.T) {
	t.Parallel()
	message := strings.Repeat("ordinary output ", 8192)
	for _, capture := range []struct {
		name string
		run  func(*ProcessProducer)
	}{
		{"writer", func(p *ProcessProducer) { _, _ = p.Writer(io.Discard, "server", "stderr").Write([]byte(message)) }},
		{"report", func(p *ProcessProducer) { p.Capture("agent", "", "", message) }},
		{"formatted log", func(p *ProcessProducer) { p.CaptureLog("server", "stderr", []byte(message)) }},
	} {
		t.Run(capture.name, func(t *testing.T) {
			t.Parallel()
			f := NewForwarder(sid, "test")
			secrets := make([]string, 2000)
			for i := range secrets {
				secrets[i] = fmt.Sprintf("credential-%08d", i)
			}
			f.Register(secrets)
			// Compare the same capture with and without registered secrets.
			// Interleave samples so a scheduling pause cannot decide the result.
			empty := NewForwarder(sid, "test")
			measure := func(registry *Forwarder) time.Duration {
				p := &ProcessProducer{f: registry, process: pid, input: make(chan processInput, 1)}
				begin := time.Now()
				capture.run(p)
				elapsed := time.Since(begin)
				if len(p.input) != 1 || p.Stats().InputChunks != 0 {
					t.Fatal("latency test did not admit its input")
				}
				return elapsed
			}
			var baseline, loaded [7]time.Duration
			for i := range baseline {
				baseline[i], loaded[i] = measure(empty), measure(f)
			}
			slices.Sort(baseline[:])
			slices.Sort(loaded[:])
			normal, elapsed := baseline[len(baseline)/2], loaded[len(loaded)/2]
			t.Logf("median caller time with zero secrets %v, with 2000 secrets %v", normal, elapsed)
			if elapsed >= 5*time.Millisecond+5*normal {
				t.Errorf("caller spent %v with 2000 secrets, baseline %v", elapsed, normal)
			}
		})
	}
}

func TestProcessMasksBeforeTruncatingCapturedOutput(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"report", "deferred report", "formatted log", "writer"} {
		for _, secret := range []string{"synthetic-boundary-credential", "synthetic" + strings.Repeat("/", MaxSecretBytes-len("synthetic"))} {
			t.Run(source+"/"+fmt.Sprint(len(secret)), func(t *testing.T) {
				t.Parallel()
				f := NewForwarder(sid, "test")
				f.Register([]string{secret})
				p := &ProcessProducer{f: f, process: pid, input: make(chan processInput, 256)}
				prefix := strings.Repeat("x", InputBytes-100)
				text := prefix + strings.ReplaceAll(secret, "/", "%2F") + strings.Repeat("y", 2*InputBytes)
				switch source {
				case "report":
					p.Capture("agent", "", "", text)
				case "deferred report":
					p.CaptureDeferred(len(text), func() func() ([]Input, []string, bool) {
						return func() ([]Input, []string, bool) {
							return []Input{{Component: "agent", Message: text, Final: true}}, nil, true
						}
					})
				case "formatted log":
					data := []byte(text)
					p.CaptureLog("agent", "stderr", data)
					clear(data)
				case "writer":
					_, _ = p.Writer(io.Discard, "agent", "stderr").Write([]byte(text))
				}
				if len(p.input) != 1 {
					t.Fatal("capture was not queued")
				}
				item := <-p.input
				if source == "formatted log" || source == "report" {
					if item.size != CaptureBytes || len(item.in.Message) != CaptureBytes {
						t.Fatalf("capture did not charge capped owned bytes: %d, %d", item.size, len(item.in.Message))
					}
				}
				p.consume(context.Background(), item)
				f.FlushSources()
				var joined strings.Builder
				for {
					batch := f.Batch(time.Now())
					if len(batch) == 0 {
						break
					}
					for _, q := range batch {
						joined.WriteString(q.Record.Message)
					}
					f.AcceptAll(batch)
				}
				got := joined.String()
				if strings.Contains(got, "synthetic") || !strings.Contains(got, "[REDACTED]") {
					t.Fatalf("boundary secret escaped screening or input was lost: %d bytes", len(got))
				}
				if source == "writer" {
					if want := prefix + "[REDACTED]" + strings.Repeat("y", 2*InputBytes); got != want {
						t.Fatal("writer output changed")
					}
				} else if len(got) > InputBytes || !strings.HasSuffix(got, truncatedMarker) {
					t.Fatalf("captured output was not capped and marked: %d bytes", len(got))
				}
			})
		}
	}
}

func TestCapturedTruncationPreservesUnicode(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"", "x"} {
		value := truncateCaptured(prefix+strings.Repeat("λ", InputBytes), false)
		if !utf8.ValidString(value) || len(value) > InputBytes || !strings.HasSuffix(value, truncatedMarker) {
			t.Fatalf("truncated string lost a character boundary: length %d, valid %t", len(value), utf8.ValidString(value))
		}
	}
}

func TestProcessInputQueueBoundsAndCopies(t *testing.T) {
	t.Parallel()
	p := &ProcessProducer{f: NewForwarder(sid, "test"), process: pid, input: make(chan processInput, 256)}
	data := []byte("private raw bytes")
	w := p.Writer(io.Discard, "client", "stderr")
	_, _ = w.Write(data)
	data[0] = 'X'
	item := <-p.input
	if item.in.Message != "private raw bytes" {
		t.Fatal("input was not copied")
	}
	p.inputBytes.Add(-int64(item.size))
	for range 256 {
		p.Capture("agent", "", "", "queued")
	}
	p.Capture("agent", "", "", "dropped")
	if s := p.Stats(); s.InputChunks != 1 || s.InputDropBytes != 7 {
		t.Fatalf("uncounted overflow: %+v", s)
	}
	p.inputBytes.Store(processRawQueueBytes)
	p.Capture("agent", "", "", "byte cap")
	if p.Stats().InputChunks != 2 {
		t.Fatal("byte cap did not count loss")
	}
}
