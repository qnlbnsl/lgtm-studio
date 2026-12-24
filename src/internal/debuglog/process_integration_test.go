package debuglog

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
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

func TestProcessWrongPinNeverSendsPayload(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	w := p.Writer(io.Discard, "runner", "stderr")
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
	if longest > testtime.Prompt(t, 250*time.Millisecond) {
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

func TestProcessStalledWorkerSharesRawAndEncodedByteBudget(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	cfg, _ := processFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	p, err := StartProcess(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(release)
		p.Close()
	})
	message := strings.Repeat("e", 128<<10)
	for range 96 {
		p.f.Capture(Input{Process: pid, Component: "runner", MessageID: RandomID(), Message: message, Final: true})
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("sender never stalled with the encoded queue retained")
	}
	for range 96 {
		p.Capture("agent", "", "", message)
	}
	encoded := p.Stats().Bytes
	raw := int(p.inputBytes.Load())
	if encoded == 0 || raw == 0 {
		t.Fatalf("the stalled worker did not retain both queues: encoded %d, raw %d", encoded, raw)
	}
	if encoded+raw > QueueBytes {
		t.Fatalf("the process retained %d encoded bytes plus %d raw bytes against a %d-byte budget", encoded, raw, QueueBytes)
	}
}

func TestProcessShutdownInterruptsExpensiveMasking(t *testing.T) {
	t.Parallel()
	cfg, _ := processFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	secrets := make([]string, 2000)
	for i := range secrets {
		secrets[i] = fmt.Sprintf("credential-%08d", i)
	}
	p, err := StartProcess(cfg, secrets)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	p.CaptureDeferred(128<<10, func() func() ([]Input, []string, bool) {
		return func() ([]Input, []string, bool) {
			close(started)
			return []Input{{Component: "server", Message: "x" + strings.Repeat(strings.Repeat("x", 254)+"λ", 511), Final: true}}, nil, true
		}
	})
	<-started
	begin := time.Now()
	p.Close()
	if time.Since(begin) > 1900*time.Millisecond {
		t.Fatal("expensive background masking blocked shutdown")
	}
	if s := p.Stats(); s.InputChunks == 0 {
		t.Fatal("interrupted masking lost its input without a count")
	}
}
