package agents

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func TestJobSandboxProgram(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "pinned")
	if err := os.WriteFile(path, []byte("original"), 0o700); err != nil {
		t.Fatal(err)
	}
	i := NewIsolation(t.Context(), IsolationOptions{})
	i.record(sandbox.Result{State: sandbox.StateWorks, Program: path})
	got, err := i.JobSandboxProgram(t.Context())
	if err != nil || got != i.result.Program {
		t.Fatalf("The job did not get the pinned sandbox: %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := i.JobSandboxProgram(t.Context()); err == nil {
		t.Error("The job accepted a changed sandbox.")
	}
	i.record(sandbox.Result{State: sandbox.StateRefused, Program: path})
	if _, err := i.JobSandboxProgram(t.Context()); err == nil {
		t.Error("The job accepted a refused sandbox.")
	}
}
