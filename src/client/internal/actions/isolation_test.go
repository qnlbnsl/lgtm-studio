package actions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPinnedActIsolatedStep(t *testing.T) {
	program := pinnedAct(t)
	workspace, repo, _ := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	for key, folder := range map[string]string{
		"MAIN": repo, "CLIENT": r.opts.StateDir, "HOST": t.TempDir(),
	} {
		path := filepath.Join(folder, "private")
		if err := os.WriteFile(path, []byte("private"), 0o600); err != nil {
			t.Fatal(err)
		}
		r.opts.Env = append(r.opts.Env, key+"="+path)
	}
	r.opts.Env = append(r.opts.Env, "DOCKER_HOST=unix:///var/run/docker.sock", "SSH_AUTH_SOCK=/socket")
	const file = ".github/workflows/isolated.yml"
	workflow := `on: push
jobs:
  isolated:
    runs-on: self-hosted
    steps:
      - uses: actions/checkout@v4
      - run: |
          set -eu
          for path in "$MAIN" "$CLIENT" "$HOST"; do
            if cat "$path" 2>/dev/null || (echo changed > "$path") 2>/dev/null; then exit 2; fi
          done
          test -z "${DOCKER_HOST:-}${SSH_AUTH_SOCK:-}"
          test ! -S /var/run/docker.sock
          test -f README.md
          touch ./new "$HOME/new" "$TMPDIR/new" "$LGTM_TEST_REPORTS/new"
          echo "isolation passed"
`
	if err := os.WriteFile(filepath.Join(repo, file), []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", file)
	gitCommand(t, repo, "commit", "--quiet", "-m", "isolation fixture")
	rec := newRecorder()
	req := &linkv1.RunAction{FolderTarget: inWorktree(), RunId: testRunID, CheckoutPath: repo,
		Commit: gitCommand(t, repo, "rev-parse", "HEAD"), File: file}
	if got := r.Run(req, rec.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %v", got)
	}
	if ended := rec.wait(t, 30*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("end = %v, step log = %q", ended, readStepLog(t, r, testRunID, 0, 1))
	}
}

func TestActionRequiresSandbox(t *testing.T) {
	workspace, repo, commit := fixture(t)
	program := filepath.Join(t.TempDir(), "act")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'act version 0.2.82'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t, program, workspace, time.Minute)
	r.opts.SandboxProgram = func(context.Context) (string, error) { return "", sandbox.ErrMissing }
	r.opts.Token = func(context.Context, string) (string, error) {
		t.Error("requested a token without a sandbox")
		return "", nil
	}
	rec := newRecorder()
	req := &linkv1.RunAction{FolderTarget: inWorktree(), RunId: testRunID, CheckoutPath: repo,
		Commit: commit, File: ".github/workflows/check.yml", FolderId: testRunID}
	if got := r.Run(req, rec.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %v", got)
	}
	if ended := rec.wait(t, 5*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != reasonIsolation {
		t.Fatalf("end = %v, want an isolation error", ended)
	}
}
