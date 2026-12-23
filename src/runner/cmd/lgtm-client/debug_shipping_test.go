package main

import (
	"bytes"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/app"
)

func TestClientDebugCapturedReportsReachSharedSession(t *testing.T) {
	t.Parallel()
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
	opts := app.Options{}
	args, _, _, close, err := installClientDebug([]string{"run", "--debug=" + strings.TrimPrefix(server.URL, "https://"), "--debug-pin=" + debuglog.CertificatePin(server.Certificate()), "--debug-session=" + session, "--debug-credential-file=" + credential}, &opts, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 1 || opts.DebugOutput == nil {
		t.Fatal("client did not attach")
	}
	opts.DebugOutput(&linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{AgentId: "agent-one", StartId: "start-one", Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "full arbitrary output planted/+secret="}}}}}, func() ([]string, bool) { return []string{"planted/+secret="}, true })
	close()
	for _, component := range []string{"agent", "adapter"} {
		data, err := os.ReadFile(filepath.Join(dir, "development", session, component+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte("agent-one")) || !bytes.Contains(data, []byte("full arbitrary output")) || bytes.Contains(data, []byte("planted")) {
			t.Fatalf("wrong captured %s output: %s", component, data)
		}
	}
}

func TestClientDebugDoesNotAttachWithoutDestinationOrToHelpers(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("LGTM_DEBUG_PIN", "invalid")
	t.Setenv("LGTM_DEBUG_CREDENTIAL_FILE", "missing")
	t.Setenv("LGTM_DEBUG_DESTINATION", "")
	opts := app.Options{}
	_, out, _, close, err := installClientDebug([]string{"run"}, &opts, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	close()
	if out != io.Discard || opts.DebugOutput != nil {
		t.Fatal("inactive launch installed shipping")
	}
	t.Setenv("LGTM_DEBUG_DESTINATION", "invalid")
	for _, role := range []string{"version", "agent-keeper", "agent-guard"} {
		if _, _, _, close, err := installClientDebug([]string{role}, &opts, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		} else {
			close()
		}
	}
}
