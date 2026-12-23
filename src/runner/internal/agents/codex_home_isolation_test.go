package agents

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func TestCodexGuardRequiresManagedHome(t *testing.T) {
	t.Parallel()
	launch := adapterLaunch{Program: "/adapter", Harness: codexHarness, Members: map[string][32]byte{"/adapter": {}}}
	for _, home := range []string{"", t.TempDir()} {
		launch.SignIn = &harnessSignIn{Home: home}
		_, err := startGuard(t.Context(), guardSpec{Launch: launch, Helper: "/helper"})
		if !errors.Is(err, errGuardAdapter) {
			t.Errorf("the guard did not refuse a Codex launch without a managed home: %v", err)
		}
	}
}

func TestRecoverEndedStartRemovesOnlyItsTemporaryFolder(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	requireIsolationTestGuardState(t, layout.state)
	r := &Runner{dir: filepath.Join(layout.state, "runner"), opts: Options{StateDir: layout.state}}
	const start = "ended"
	temp, other := sandbox.TempFolder(layout.state, start), sandbox.TempFolder(layout.state, "other")
	for _, folder := range []string{r.dir, filepath.Join(temp, ".git"), other} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	lease, err := openGuardLease(r.journalPath(start), true)
	if err != nil {
		t.Fatal(err)
	}
	_ = lease.Close()
	if err := r.saveJournal(guardJournal{
		AgentID: "agent", StartID: start, RunID: "run", Phase: guardRefused, GroupGone: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("recovery retained an ended start's mount point: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("recovery removed another start's temporary folder: %v", err)
	}
}

func TestCodexHomeDropsUnmanagedInputsOnRestart(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	home, err := agentHarnessHome(state, "agent")
	if err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(state, "owner-instructions")
	if err := os.WriteFile(owner, []byte("personal instructions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(owner, filepath.Join(home, "AGENTS.override.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "auth.json", "auth.lock", "config.toml", "conversation"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("from a previous run"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := prepareCodexHome(home, "", false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "AGENTS.override.md", "auth.json", "auth.lock"} {
		if _, err := os.Lstat(filepath.Join(home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the home retains %s: %v", name, err)
		}
	}
	for path, want := range map[string]string{
		filepath.Join(home, "config.toml"):  codexHomeConfig,
		filepath.Join(home, "conversation"): "from a previous run",
		owner:                               "personal instructions",
	} {
		if value, err := os.ReadFile(path); err != nil || string(value) != want {
			t.Errorf("the contents of %s changed unexpectedly: %v", filepath.Base(path), err)
		}
	}
}
