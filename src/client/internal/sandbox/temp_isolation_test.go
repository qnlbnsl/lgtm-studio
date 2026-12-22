package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSandboxTempRejectsARedirectedParent(t *testing.T) {
	t.Parallel()
	layout := newLayout(t)
	const start = "start"
	folder := TempFolder(layout.state, start)
	outside := t.TempDir()
	parent := filepath.Dir(folder)
	if err := os.MkdirAll(filepath.Dir(parent), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, parent); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(outside, filepath.Base(folder))
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	plan, err := NewPlan(Spec{StateFolder: layout.state, StartID: start, Home: layout.home, AgentFolder: layout.worktree})
	if err == nil {
		plan.Close()
		t.Error("the sandbox accepted a temporary folder outside the state folder")
	}
	if err := RemoveTempFolder(layout.state, start); err == nil {
		t.Error("cleanup accepted a redirected temporary parent")
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("cleanup removed a folder outside the state folder: %v", err)
	}
}

func TestNestedCodexProbeGetsATemporaryHome(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the scripted wrapper uses the Linux command line")
	}
	opts := probeLayout(t, "")
	wrapper := fakeProgram(t, `while [ "$1" != -- ]; do shift; done
shift
exec "$@"`)
	probe := fakeProgram(t, `set -eu
case "$CODEX_HOME" in "$HOME"/.local/state/lgtm-client/sandbox/probe/codex-*) ;; *) exit 1 ;; esac
test -d "$CODEX_HOME"
test -z "$(ls -A "$CODEX_HOME")"
echo fixture > "$CODEX_HOME/created"`)
	if err := probeNested(t.Context(), wrapper, opts, []string{probe}, []string{"sandbox", "--", "true"}); err != nil {
		t.Fatal("the probe did not receive a fresh Codex home", err)
	}
	if files := leftovers(t, opts); len(files) != 0 {
		t.Fatalf("the nested probe left files behind: %v", files)
	}
}
