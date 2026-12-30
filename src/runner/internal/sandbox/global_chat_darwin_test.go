package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGlobalChatTemporaryFolder checks that a program in a global chat starts and has a temporary
// folder that it can write, and that the listing of the root folder opens nothing below it.
func TestGlobalChatTemporaryFolder(t *testing.T) {
	t.Parallel()
	spec := architectureToolsSpec(t)
	spec.ArchitectureTools, spec.ToolSocket, spec.RunnerProgram = false, "", ""
	plan, err := NewPlan(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	private := filepath.Join(filepath.Dir(spec.StateFolder), "private")
	writeFile(t, private, "synthetic")
	const script = `
set -eu
test "$CLAUDE_CODE_TMPDIR" = "$TMPDIR"
mkdir "$CLAUDE_CODE_TMPDIR/claude"
echo private > "$CLAUDE_CODE_TMPDIR/claude/file"
if ls /Users 2>/dev/null; then exit 2; fi
if ls /private/tmp 2>/dev/null; then exit 3; fi
if mkdir "/tmp/$2" 2>/dev/null; then exit 4; fi
if cat "$1" 2>/dev/null; then exit 5; fi
`
	cmd, err := Wrap(SandboxExec, plan, []string{"/bin/sh", "-c", script, "sh", private, filepath.Base(t.TempDir()) + "-lgtm"})
	if err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), cmd.Path, cmd.Args[1:]...)
	run.Dir = plan.Dir
	run.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + os.TempDir()}, plan.Env...)
	if data, err := run.CombinedOutput(); err != nil {
		t.Fatalf("global chat temporary folder: %v\n%s", err, data)
	}
}
