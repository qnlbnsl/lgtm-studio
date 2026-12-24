package actions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func bindStudioSetup(t *testing.T, repo string, req *link.RunAction) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, ".lgtm"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".lgtm", "studio.json"), []byte(`{"version":1,"summary":"Fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", ".lgtm/studio.json")
	gitCommand(t, repo, "commit", "-m", "Select setup")
	req.Branch = gitCommand(t, repo, "branch", "--show-current")
	req.StudioSetupObject = gitCommand(t, repo, "rev-parse", "HEAD:.lgtm/studio.json")
	req.EventName = "repository_dispatch"
}

func TestStudioDispatch(t *testing.T) {
	workspace, repo, _ := fixture(t)
	const file = ".github/workflows/check.yml"
	data := []byte(`on: pull_request
jobs:
  check:
    if: github.event_name == 'repository_dispatch'
    runs-on: ubuntu-latest
    steps:
      - run: echo "dispatched ${{ github.event.action }}"
      - if: github.event_name == 'pull_request'
        run: echo "${{ github.event.pull_request.number }}"
  other:
    if: github.event_name == 'pull_request'
    runs-on: ubuntu-latest
    steps:
      - run: exit 1
`)
	if err := os.WriteFile(filepath.Join(repo, file), data, 0600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", "-A")
	gitCommand(t, repo, "commit", "--quiet", "-m", "workflow")
	r := newTestRunner(t, pinnedAct(t), workspace, time.Minute)
	r.opts.ExtraArgs = nil
	r.opts.Token = func(context.Context, string) (string, error) {
		t.Error("requested a GitHub credential")
		return "", nil
	}
	rec := newRecorder()
	req := approvedRun(t, newActionRunID(), repo, gitCommand(t, repo, "rev-parse", "HEAD"), file)
	req.FolderId = "fixture"
	bindStudioSetup(t, repo, req)
	req.EventPayload = []byte(`{"action":"studio:task_completed"}`)
	if got := r.Run(req, rec.emit); got != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(got)
	}
	ended := rec.wait(t, 30*time.Second)
	if ended.GetOutcome() != link.RunState_RUN_STATE_PASSED {
		t.Fatal(ended)
	}
	if log := readStepLog(t, r, req.RunId, 0, 0); !strings.Contains(log, "dispatched studio:task_completed") {
		t.Fatal(log)
	}
	// A mapping withdrawn outside Studio must stop a queued command too.
	if err := os.WriteFile(filepath.Join(repo, ".lgtm", "studio.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "commit", "-am", "Remove triggers")
	stale := approvedRun(t, newActionRunID(), repo, req.Commit, file)
	stale.EventName, stale.Branch, stale.StudioSetupObject, stale.EventPayload = req.EventName, req.Branch, req.StudioSetupObject, req.EventPayload
	if got := r.Run(stale, rec.emit); got != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(got)
	}
	if end := rec.wait(t, 30*time.Second); end.Outcome != link.RunState_RUN_STATE_ERRORED || !strings.Contains(end.Reason, "trigger setup changed") {
		t.Fatal(end)
	}
}

func TestStudioDispatchMissingInput(t *testing.T) {
	workspace, repo, _ := fixture(t)
	const file = ".github/workflows/check.yml"
	data := []byte(`on: repository_dispatch
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - run: echo "${{ github.event.pull_request.number }}"
`)
	if err := os.WriteFile(filepath.Join(repo, file), data, 0600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "commit", "-am", "Missing input")
	r := newTestRunner(t, pinnedAct(t), workspace, time.Minute)
	rec := newRecorder()
	req := approvedRun(t, newActionRunID(), repo, gitCommand(t, repo, "rev-parse", "HEAD"), file)
	bindStudioSetup(t, repo, req)
	req.EventPayload = []byte(`{"action":"unrelated"}`)
	if _, _, _, err := (&run{request: req}).event(Parse(file, data)); err == nil {
		t.Fatal("accepted unrelated dispatch")
	}
	req.EventPayload = []byte(`{"action":"studio:review_finished"}`)
	if got := r.Run(req, rec.emit); got != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(got)
	}
	if end := rec.wait(t, 30*time.Second); end.Outcome != link.RunState_RUN_STATE_FAILED {
		t.Fatal(end)
	}
	if log := readStepLog(t, r, req.RunId, 0, 0); !strings.Contains(log, "Missing action input") {
		t.Fatal(log)
	}
}
