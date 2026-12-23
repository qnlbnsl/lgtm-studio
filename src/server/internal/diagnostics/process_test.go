package diagnostics

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func processFixture(t *testing.T, handler http.Handler) (*debuglog.ProcessConfig, *httptest.Server) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte("synthetic-collector-credential"), 0600); err != nil {
		t.Fatal(err)
	}
	return &debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()), CredentialFile: path, Session: sid, Build: "test"}}, server
}

func TestProcessCollectorCoverageAndFullOutput(t *testing.T) {
	t.Parallel()
	c := collector(t)
	cfg, _ := processFixture(t, c)
	secret := "synthetic/+password="
	want := strings.Repeat("normal λ\n", 11000) + "[REDACTED]\n"
	// Use the collector's append credential for the full source matrix.
	if err := os.WriteFile(cfg.CredentialFile, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c.mu.Lock()
	c.now = func() time.Time { return now }
	c.mu.Unlock()
	for _, component := range []string{"desktop", "renderer", "server", "runner", "adapter", "agent", "database", "vault", "editor"} {
		// This test covers source fidelity, independently of the sender rate limit.
		c.mu.Lock()
		now = now.Add(time.Second)
		c.mu.Unlock()
		p, err := debuglog.StartProcess(cfg, []string{secret})
		if err != nil {
			t.Fatal(err)
		}
		p.Capture(component, "agent-one", "start-one", strings.Repeat("normal λ\n", 11000)+"synthetic%2F%2Bpassword%3D\n")
		p.Close()
		data, err := os.ReadFile(filepath.Join(c.dir, "sender", sid, component+".jsonl"))
		if err != nil {
			t.Fatalf("%s: %v; producer stats: %+v", component, err, p.Stats())
		}
		var joined strings.Builder
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			var record debugv1.DebugRecord
			if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(line, &record); err != nil {
				t.Fatal(err)
			}
			if record.SessionId != sid || record.Correlation["agent_id"] != "agent-one" || record.Time == "" || len(line)+1 > debuglog.RecordLimit {
				t.Fatalf("wrong source envelope: %v", &record)
			}
			joined.WriteString(record.Message)
		}
		if joined.String() != want {
			t.Fatalf("%s output got %d bytes, want %d", component, joined.Len(), len(want))
		}
	}
}

func TestProcessUnavailableSnapshotCountsLossAtShutdown(t *testing.T) {
	t.Parallel()
	c := collector(t)
	cfg, _ := processFixture(t, c)
	if err := os.WriteFile(cfg.CredentialFile, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := debuglog.StartProcess(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !p.CaptureDeferred(64, func() func() ([]debuglog.Input, []string, bool) {
		return func() ([]debuglog.Input, []string, bool) { return nil, nil, false }
	}) {
		t.Fatal("report was not admitted")
	}
	begin := time.Now()
	p.Close()
	if time.Since(begin) > 1900*time.Millisecond {
		t.Fatal("snapshot retry blocked shutdown")
	}
	if s := p.Stats(); s.InputChunks != 1 || s.InputDropBytes != 64 {
		t.Fatalf("uncounted report loss: %+v", s)
	}
	data, err := os.ReadFile(filepath.Join(c.dir, "sender", sid, "forwarder.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("InputChunks:1")) {
		t.Fatal("loss was absent from shipped summary")
	}
}
