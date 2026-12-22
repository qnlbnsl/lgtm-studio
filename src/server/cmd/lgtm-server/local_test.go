package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

func TestDesktopPipeLifetime(t *testing.T) {
	t.Parallel()
	input, parent := io.Pipe()
	defer input.Close()
	defer parent.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go stopOnEOF(input, cancel)
	if _, err := io.WriteString(parent, "still running"); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("Data on the parent pipe stopped the server.")
	}
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(testtime.Prompt(t, time.Second)):
		t.Fatal("The server did not stop after its desktop parent closed the pipe.")
	}
}

func TestLocalCommandsRejectMixedSettingsBeforeOpening(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "unused")
	env := map[string]string{
		"LGTM_SERVER_PROFILE":          "local",
		"LGTM_DATA_FOLDER":             dir,
		"LGTM_OPENBAO_CREDENTIAL_FILE": privateDetail,
		"LGTM_WEB_PASSWORD":            commandPassword,
	}
	for _, args := range [][]string{nil, {"join-token", "--hosts-server"}} {
		result := callRun(t.Context(), args, lookupMap(env))
		if result.code != exitFailed || result.stdout != "" || result.stderr == "" ||
			strings.Contains(result.stderr, privateDetail) || strings.Contains(result.stderr, commandPassword) {
			t.Fatal("A local command accepted mixed settings or disclosed credentials.")
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("Invalid settings opened a workspace.")
		}
	}
}
