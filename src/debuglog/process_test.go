package debuglog

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
)

func TestProcessSourcesShareSessionAndScreenBeforeQueue(t *testing.T) {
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
	case <-time.After(100 * time.Millisecond):
		t.Error("capture waited for shipping")
	}
	f.mu.Unlock()
}

func TestProcessSettingRequiresExplicitDestinationAndSharedSession(t *testing.T) {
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
	f := NewForwarder(sid, "test")
	secrets := make([]string, 2000)
	for i := range secrets {
		secrets[i] = fmt.Sprintf("credential-%08d", i)
	}
	f.Register(secrets)
	p := &ProcessProducer{f: f, process: pid, input: make(chan processInput, 256)}
	message := strings.Repeat("ordinary output ", 8192)
	for _, capture := range []struct {
		name string
		run  func()
	}{
		{"writer", func() { _, _ = p.Writer(io.Discard, "server", "stderr").Write([]byte(message)) }},
		{"report", func() { p.Capture("agent", "", "", message) }},
	} {
		t.Run(capture.name, func(t *testing.T) {
			begin := time.Now()
			capture.run()
			elapsed := time.Since(begin)
			t.Logf("caller returned in %v", elapsed)
			if elapsed >= 5*time.Millisecond {
				t.Errorf("caller spent %v masking or encoding", elapsed)
			}
		})
	}
	if len(p.input) != 2 || p.Stats().InputChunks != 0 {
		t.Fatal("latency test did not admit both inputs")
	}
}

func TestProcessInputQueueBoundsAndCopies(t *testing.T) {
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
	p.inputBytes.Store(QueueBytes)
	p.Capture("agent", "", "", "byte cap")
	if p.Stats().InputChunks != 2 {
		t.Fatal("byte cap did not count loss")
	}
}
