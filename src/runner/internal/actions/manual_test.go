package actions

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPinnedActManualArtifact(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("The offline artifact fixture needs Python 3.")
	}
	workspace, repo, _ := fixture(t)
	const file = ".github/workflows/manual.yml"
	for name, dest := range map[string]string{"check.yml": file, "artifact.py": "artifact.py"} {
		data, err := os.ReadFile(filepath.Join("testdata", "manual", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, dest), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".actrc"), []byte("--env FROM_CHECKOUT_RC=bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", "-A")
	gitCommand(t, repo, "commit", "--quiet", "-m", "manual workflow")
	r := newTestRunner(t, program, workspace, time.Minute)
	r.opts.ExtraArgs = nil
	rec := newRecorder()
	req := approvedRun(t, newActionRunID(), repo, gitCommand(t, repo, "rev-parse", "HEAD"), file)
	req.EventName = "workflow_dispatch"
	req.EventPayload = []byte(`{"inputs":{"label":"preview","publish":false}}`)
	if got := r.Run(req, rec.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("start = %s", got)
	}
	ended := rec.wait(t, 30*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Errorf("run ended with %v", ended)
	}
	for job, want := range []string{"uploaded", "downloaded"} {
		log := readStepLog(t, r, req.RunId, uint32(job), 1)
		if !strings.Contains(log, want+" preview:3:dry") {
			t.Errorf("job %d log = %q", job, log)
		}
	}
}

func TestWorkflowApprovalCoversTheWholeFile(t *testing.T) {
	t.Parallel()
	workspace, repo, _ := fixture(t)
	const file = ".github/workflows/check.yml"
	digest := approvedDigest(t, repo, file)
	path := filepath.Join(repo, file)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if digest != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal("The listing did not hash the original bytes.")
	}
	if err := os.WriteFile(path, append(data, []byte("# A new revision.\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", file)
	gitCommand(t, repo, "commit", "--quiet", "-m", "new workflow")
	commit := gitCommand(t, repo, "rev-parse", "HEAD")
	// Restore the approved bytes only in the working tree.
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "act")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'act version 0.2.82'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{digest, "", "invalid"} {
		r := newTestRunner(t, program, workspace, time.Minute)
		r.opts.Token = func(context.Context, string) (string, error) {
			t.Error("Requested a token for unapproved content.")
			return "", nil
		}
		rec := newRecorder()
		req := &linkv1.RunAction{
			RunId: testRunID, FolderTarget: inWorktree(), CheckoutPath: repo, FolderId: testRunID,
			File: file, WorkflowSha256: input, Commit: commit,
		}
		if got := r.Run(req, rec.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
			t.Fatalf("start = %s", got)
		}
		ended := rec.wait(t, 10*time.Second)
		if ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != reasonUnapproved || len(rec.snapshot()) != 1 {
			t.Fatalf("unapproved run ended with %v", ended)
		}
	}
}

func TestManualEventRefusesInvalidInputs(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/manual/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	workflow := Parse(".github/workflows/manual.yml", data)
	for _, payload := range []string{
		`{}`,
		`{"inputs":null}`,
		`{"inputs":["preview"]}`,
		`{"inputs":{"label":"unlisted"}}`,
		`{"inputs":{"label":"preview","unknown":true}}`,
		`{"inputs":{"label":"stable","count":"3"}}`,
	} {
		c := &run{request: &linkv1.RunAction{EventName: "workflow_dispatch", EventPayload: []byte(payload)}}
		if _, _, _, err := c.event(workflow); err == nil {
			t.Errorf("accepted invalid dispatch payload %q", payload)
		}
	}
}

func TestWorkflowListingDoesNotFollowDirectoryLinks(t *testing.T) {
	t.Parallel()
	for _, part := range []string{".github", WorkflowsFolder} {
		t.Run(part, func(t *testing.T) {
			t.Parallel()
			_, repo, _ := fixture(t)
			folder := filepath.Join(repo, part)
			if err := os.Rename(folder, folder+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(folder)+"-real", folder); err != nil {
				t.Fatal(err)
			}
			list, err := List(repo)
			if err != nil || len(list.GetActions()) != 0 {
				t.Errorf("listed workflows under link %s, got %v, %v", part, list, err)
			}
		})
	}
}
