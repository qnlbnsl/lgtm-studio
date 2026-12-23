package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// The service of a machine that is not joined yet waits quietly instead of failing (issue 1661).
func TestRunWaitsForJoinWithItsFlag(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("LGTM_CLIENT_STATE_DIR", commandStateDir(t))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var out, errOut bytes.Buffer
	code := runContext(ctx, []string{"run", WaitForJoinFlag}, nil, &out, &errOut)
	if code != 0 {
		t.Errorf("run %s: return code %d, want 0 after its stop; stderr %q", WaitForJoinFlag, code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "client_waiting_for_join") || strings.Contains(errOut.String(), "client_start_failed") {
		t.Errorf("run %s: stderr %q, want only the wait", WaitForJoinFlag, errOut.String())
	}
}
