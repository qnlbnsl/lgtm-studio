package debuglog

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHelperStopsStalledRequestWithinQuitBudget(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	var once sync.Once
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		once.Do(func() { close(started) })
		<-r.Context().Done()
	}))
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("synthetic-collector-credential"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	var statuses bytes.Buffer
	finished := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	go func() {
		finished <- RunHelper(ctx, HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: CertificatePin(server.Certificate()), CredentialFile: credential, Session: sid, Generation: "generation"}, reader, &statuses)
	}()
	frame := Input{Generation: "generation", Process: pid, Component: "desktop", MessageID: sid, MessageBase64: base64.StdEncoding.EncodeToString([]byte("ordinary output\n")), Final: true}
	if err := json.NewEncoder(writer).Encode(frame); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request never started")
	}
	start := time.Now()
	writer.Close()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 1850*time.Millisecond {
		t.Fatalf("helper added %s to quit", elapsed)
	}
	var last HelperStatus
	for _, line := range bytes.Split(bytes.TrimSpace(statuses.Bytes()), []byte("\n")) {
		if err := json.Unmarshal(line, &last); err != nil {
			t.Fatal(err)
		}
	}
	if last.Stats.Records != 0 || last.Stats.Drops.Shutdown.Fragments != 1 {
		t.Fatalf("missing shutdown accounting: %+v", last)
	}
}
