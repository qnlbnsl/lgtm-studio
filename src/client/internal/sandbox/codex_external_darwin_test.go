package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// This integration check runs the pinned app server without a user session.
func TestInstalledCodexExternalSandbox(t *testing.T) {
	// Serial. This test uses the installed Codex adapter cache and the account home.
	cache := os.Getenv("STUDIO_TEST_CODEX_CACHE")
	if cache == "" {
		t.Skip("set STUDIO_TEST_CODEX_CACHE to the pinned Codex adapter directory")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(cache, "codex-0.172.0-*", "codex"))
	if err != nil || len(files) != 1 {
		t.Fatal("expected one pinned Codex program")
	}
	opts := seatbeltProbeOptions(t)
	opts.Home, opts.Codex = home, files
	result := Probe(t.Context(), opts)
	if result.State != StateWorks || !result.CodexExternalSandbox || len(result.Nested) != 0 {
		t.Fatalf("external sandbox check failed, state %v, capability %v", result.State, result.CodexExternalSandbox)
	}
}
