package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/diagnostics"
)

func TestExplicitExistingSourceCaptureScreensSplitInput(t *testing.T) {
	t.Parallel()
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	c, err := diagnostics.NewCollector(dir, map[string]string{"development": "test-token"}, diagnostics.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server := httptest.NewTLSServer(c)
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	secret := filepath.Join(t.TempDir(), "secret")
	for path, value := range map[string]string{credential: "test-token", secret: "synthetic/+secret="} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	input := strings.Repeat("x", (128<<10)-5) + "synthetic/+secret=" + strings.Repeat("λ\n", 30000)
	args := []string{"--debug=" + strings.TrimPrefix(server.URL, "https://"), "--debug-pin=" + debuglog.CertificatePin(server.Certificate()), "--debug-session=" + session, "--debug-credential-file=" + credential, "--component=database", "--secret-file=" + secret}
	var diagnostics bytes.Buffer
	if code := run(args, strings.NewReader(input), &diagnostics); code != 0 {
		t.Fatalf("capture exit %d: %s", code, &diagnostics)
	}
	data, err := os.ReadFile(filepath.Join(dir, "development", session, "database.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var record struct{ Message string }
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		joined.WriteString(record.Message)
	}
	want := strings.ReplaceAll(input, "synthetic/+secret=", "[REDACTED]")
	if joined.String() != want {
		t.Fatalf("captured %d bytes, want %d", joined.Len(), len(want))
	}
}
