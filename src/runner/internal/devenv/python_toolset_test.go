package devenv

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestPython3SuiteUsesSelectedPython(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The client resolves tools inside the Linux worker on Windows.")
	}
	state := t.TempDir()
	put(t, filepath.Join(state, "tools", "python", "3.15.1", "bin", "python3"), "#!/bin/sh\necho Python 3.15.1\n")
	checkout := manifestFixture(t, map[string]string{".python-version": "3.15"})
	env := []string{"HOME=" + t.TempDir(), "PATH=", "LGTM_RUNNER_STATE_DIR=" + state, "LGTM_RUNNER_INSTALL_TOOLS=0"}
	minimum := map[string]string{"python3": "3.15"}
	selected, err := ResolveForTest(t.Context(), checkout, env, minimum)
	if err != nil || selected.Versions["python3"] != "3.15.1" {
		t.Fatalf("suite selected %v: %v", selected, err)
	}
	if found := Available(t.Context(), env); found["python3"] != "3.15.1" {
		t.Fatalf("client reported %v", found)
	}
}
