package debuglog

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func processFixture(t *testing.T, handler http.Handler) (*ProcessConfig, *httptest.Server) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte("synthetic-collector-credential"), 0600); err != nil {
		t.Fatal(err)
	}
	return &ProcessConfig{HelperConfig: HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: CertificatePin(server.Certificate()), CredentialFile: path, Session: sid, Build: "test"}}, server
}

func TestProcessCollectorCoverageAndFullOutput(t *testing.T) {
	c := collector(t)
	cfg, _ := processFixture(t, c)
	secret := "synthetic/+password="
	want := strings.Repeat("normal λ\n", 11000) + "[REDACTED]\n"
	// Use the collector's append credential for the full source matrix.
	if err := os.WriteFile(cfg.CredentialFile, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, component := range []string{"desktop", "renderer", "server", "client", "adapter", "agent", "database", "vault", "editor"} {
		p, err := StartProcess(cfg, []string{secret})
		if err != nil {
			t.Fatal(err)
		}
		p.Capture(component, "agent-one", "start-one", strings.Repeat("normal λ\n", 11000)+"synthetic%2F%2Bpassword%3D\n")
		p.Close()
		data, err := os.ReadFile(filepath.Join(c.dir, "sender", sid, component+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		var joined strings.Builder
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			var record debugv1.DebugRecord
			if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(line, &record); err != nil {
				t.Fatal(err)
			}
			if record.SessionId != sid || record.Correlation["agent_id"] != "agent-one" || record.Time == "" || len(line)+1 > RecordLimit {
				t.Fatalf("wrong source envelope: %v", &record)
			}
			joined.WriteString(record.Message)
		}
		if joined.String() != want {
			t.Fatalf("%s output got %d bytes, want %d", component, joined.Len(), len(want))
		}
	}
}

func TestProcessWrongPinNeverSendsPayload(t *testing.T) {
	var requests atomic.Int64
	cfg, _ := processFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); io.Copy(io.Discard, r.Body) }))
	cfg.Pin = "sha256/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	p, err := StartProcess(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Capture("server", "", "", "ordinary private log")
	p.Close()
	if requests.Load() != 0 {
		t.Fatal("payload reached an unpinned destination")
	}
}

func TestProcessStalledCollectorDoesNotBlockLoggingOrQuit(t *testing.T) {
	started := make(chan struct{}, 1)
	cfg, _ := processFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	p, err := StartProcess(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := p.Writer(io.Discard, "client", "stderr")
	io.WriteString(w, "normal log\n")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("sender never connected")
	}
	longest := time.Duration(0)
	for range 12000 {
		begin := time.Now()
		io.WriteString(w, strings.Repeat("x", 900))
		longest = max(longest, time.Since(begin))
	}
	if longest > 250*time.Millisecond {
		t.Fatalf("logging heartbeat gap: %v", longest)
	}
	t.Logf("maximum logging heartbeat gap: %v", longest)
	s := p.Stats()
	if s.Bytes > QueueBytes || s.Records > QueueRecords || s.Drops.Capacity.Fragments+s.InputChunks == 0 {
		t.Fatalf("unbounded or unexercised outage: %+v", s)
	}
	t.Logf("queue high-water: %d bytes, %d records", s.HighBytes, s.HighRecords)
	begin := time.Now()
	p.Close()
	if time.Since(begin) > 1900*time.Millisecond {
		t.Fatal("quit exceeded two-second shipping budget")
	}
}
