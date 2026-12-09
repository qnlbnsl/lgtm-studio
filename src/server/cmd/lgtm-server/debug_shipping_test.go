package main

import (
	"bytes"
	"encoding/json"
	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemporaryServerDebugIsOffByDefault(t *testing.T) {
	calls := 0
	lookup := func(k string) (string, bool) { calls++; return "", false }
	out, errout, close, err := installServerDebug(nil, lookup, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if out != io.Discard || errout != io.Discard {
		t.Fatal("ordinary launch wrapped the normal log output")
	}
	if calls != 0 {
		t.Fatal("inactive shipping inspected secret settings")
	}
}

func TestServerDebugMirrorsFullNormalOutputAndMasksConfiguredSecrets(t *testing.T) {
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	c, err := debuglog.NewCollector(dir, map[string]string{"development": "test-token"}, debuglog.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server := httptest.NewTLSServer(c)
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()), CredentialFile: credential, Session: session}}
	lookup := func(k string) (string, bool) {
		if k == "LGTM_WEB_PASSWORD" {
			return "synthetic/+password=", true
		}
		return "", false
	}
	var normal bytes.Buffer
	out, _, close, err := installServerDebug(cfg, lookup, &normal, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	message := strings.Repeat("full ordinary λ\n", 6000) + "synthetic%2F%2Bpassword%3D\n"
	io.WriteString(out, message)
	close()
	if normal.String() != message {
		t.Fatal("debug integration changed normal output")
	}
	data, err := os.ReadFile(filepath.Join(dir, "development", session, "server.jsonl"))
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
	if joined.String() != strings.ReplaceAll(message, "synthetic%2F%2Bpassword%3D", "[REDACTED]") {
		t.Fatal("server output was truncated or its secret was not masked")
	}
}
