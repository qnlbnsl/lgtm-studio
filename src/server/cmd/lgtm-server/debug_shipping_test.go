package main

import (
	"bytes"
	"encoding/json"
	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
	"io"
	"log"
	"log/slog"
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
	var normal, structured bytes.Buffer
	original := slog.Default()
	priorOutput, priorFlags := log.Writer(), log.Flags()
	prior := slog.New(slog.NewJSONHandler(&structured, nil))
	slog.SetDefault(prior)
	defer func() { slog.SetDefault(original); log.SetOutput(priorOutput); log.SetFlags(priorFlags) }()
	out, _, close, err := installServerDebug(cfg, lookup, &normal, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	message := strings.Repeat("full ordinary λ\n", 6000) + "synthetic%2F%2Bpassword%3D\n"
	io.WriteString(out, message)
	slog.Warn("test sweep failed", "error", "synthetic/+password=")
	slog.Warn("action queue sweep failed")
	close()
	if slog.Default() != prior {
		t.Fatal("default logger was not restored")
	}
	slog.Warn("after debug shutdown")
	if !strings.Contains(structured.String(), "test sweep failed") || !strings.Contains(structured.String(), "after debug shutdown") {
		t.Fatal("normal structured output changed")
	}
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
	if !strings.HasPrefix(joined.String(), strings.ReplaceAll(message, "synthetic%2F%2Bpassword%3D", "[REDACTED]")) || !strings.Contains(joined.String(), "test sweep failed") || !strings.Contains(joined.String(), "action queue sweep failed") || strings.Contains(joined.String(), "synthetic") || strings.Contains(joined.String(), "after debug shutdown") {
		t.Fatal("server output was truncated or its secret was not masked")
	}
}

func TestServerDebugPreservesStockDefaultLogger(t *testing.T) {
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	collector, err := debuglog.NewCollector(dir, map[string]string{"sender": "test-token"}, debuglog.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	server := httptest.NewTLSServer(collector)
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()), CredentialFile: credential, Session: session}}
	original := slog.Default()
	priorOutput, priorFlags := log.Writer(), log.Flags()
	defer func() { slog.SetDefault(original); log.SetOutput(priorOutput); log.SetFlags(priorFlags) }()
	var normal bytes.Buffer
	log.SetOutput(&normal)
	_, _, close, err := installServerDebug(cfg, func(string) (string, bool) { return "", false }, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	slog.Warn("stock default warning")
	close()
	slog.Warn("after stock debug shutdown")
	if slog.Default() != original || !strings.Contains(normal.String(), "stock default warning") || !strings.Contains(normal.String(), "after stock debug shutdown") {
		t.Fatal("stock logger changed behavior")
	}
	data, err := os.ReadFile(filepath.Join(dir, "sender", session, "server.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("stock default warning")) || bytes.Contains(data, []byte("after stock debug shutdown")) {
		t.Fatal("stock logger capture lifetime was wrong")
	}
}
