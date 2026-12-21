package actions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/devenv/devtest"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPinnedActUsesCommitTools(t *testing.T) {
	// Serial. This case changes the process environment.
	program := pinnedAct(t)
	workspace, repo, _ := fixture(t)
	home := devtest.ToolDir(t)
	t.Setenv("HOME", home)
	versions := filepath.Join(home, ".nvm", "versions", "node")
	for name, version := range map[string]string{
		"v24.14.0/bin/node": "v24.14.0",
		"v26.13.0/bin/node": "v26.13.0",
		"v26.13.0/bin/pnpm": "12.16.1",
	} {
		path := filepath.Join(versions, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+version+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const file = ".github/workflows/tools.yml"
	const workflow = `on: push
jobs:
  tools:
    runs-on: self-hosted
    steps:
      - run: |
          set -eu
          echo "tools $(node --version) $(pnpm --version)"
          if ( : >> "$(command -v node)" ) 2>/dev/null; then exit 1; fi
          test -w "$HOME"
`
	for name, data := range map[string]string{
		file: workflow, ".nvmrc": "26.13.0", "package.json": `{"packageManager":"pnpm@12.16.1"}`,
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitCommand(t, repo, "add", file, ".nvmrc", "package.json")
	gitCommand(t, repo, "commit", "--quiet", "-m", "pin tools")
	// Only the requested commit should influence the run.
	if err := os.WriteFile(filepath.Join(repo, ".nvmrc"), []byte("24.14.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t, program, workspace, time.Minute)
	search := "PATH=" + filepath.Join(versions, "v24.14.0", "bin") + ":/usr/bin:/bin"
	r.opts.Env = []string{search, "HOME=" + home}
	rec := newRecorder()
	req := approvedRun(t, newActionRunID(), repo, gitCommand(t, repo, "rev-parse", "HEAD"), file)
	if got := r.Run(req, rec.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %v", got)
	}
	if ended := rec.wait(t, 30*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("end = %v", ended)
	}
	if log := readStepLog(t, r, req.RunId, 0, 0); !strings.Contains(log, "tools v26.13.0 12.16.1") {
		t.Fatalf("step log = %q", log)
	}
	if r.opts.Env[0] != search {
		t.Fatal("the run changed the client's search path")
	}
}

func TestActionMissingToolBeforeToken(t *testing.T) {
	// Serial. This case changes the process environment.
	workspace, repo, _ := fixture(t)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(repo, ".nvmrc"), []byte("999.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", ".nvmrc")
	gitCommand(t, repo, "commit", "--quiet", "-m", "require unavailable Node")
	program := filepath.Join(t.TempDir(), "act")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'act version "+PinnedVersion+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t, program, workspace, time.Minute)
	r.opts.Env = []string{"PATH=" + t.TempDir()}
	r.opts.SandboxProgram = func(context.Context) (string, error) { return "/unused", nil }
	r.opts.Token = func(context.Context, string) (string, error) {
		t.Error("requested a token without a compatible toolchain")
		return "", nil
	}
	rec := newRecorder()
	req := approvedRun(t, testRunID, repo, gitCommand(t, repo, "rev-parse", "HEAD"), ".github/workflows/check.yml")
	req.FolderId = testRunID
	if got := r.Run(req, rec.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %v", got)
	}
	ended := rec.wait(t, 10*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || !strings.Contains(ended.GetReason(), "999.0.0") {
		t.Fatalf("end = %v, want the missing Node version", ended)
	}
}
