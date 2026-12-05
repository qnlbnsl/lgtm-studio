package actions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const compatibilityFile = ".github/workflows/ci.yml"
const compatibilityRun = "018f0c11-1111-7111-8111-111111111111"

func compatibilityCheckout(t *testing.T) (string, string, string) {
	t.Helper()
	workspace := t.TempDir()
	checkout := filepath.Join(workspace, "repo")
	path := filepath.Join(checkout, compatibilityFile)
	data, err := os.ReadFile("testdata/compatibility/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, checkout, "init", "--quiet")
	gitCommand(t, checkout, "add", "-A")
	gitCommand(t, checkout, "commit", "--quiet", "-m", "fixture")
	return workspace, checkout, gitCommand(t, checkout, "rev-parse", "HEAD")
}

func TestCompatibilityListingKeepsTheLargeWorkflow(t *testing.T) {
	_, checkout, _ := compatibilityCheckout(t)
	reply, err := List(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.GetActions()) != 1 || len(reply.GetActions()[0].GetJobs()) != 25 || proto.Size(reply) > replyLimit {
		t.Fatalf("large workflow listing has %d files and uses %d bytes", len(reply.GetActions()), proto.Size(reply))
	}
	if got := len(reply.GetActions()[0].GetJobs()[24].GetSteps()); got != 6 {
		t.Fatalf("last listed job has %d steps, want 6", got)
	}
	t.Logf("The workflow lists 25 jobs in %d bytes.", proto.Size(reply))
}

func TestCompatibilityRunnerKeepsArtifactsAndSeparateMatrixLogs(t *testing.T) {
	workspace, checkout, commit := compatibilityCheckout(t)
	program := filepath.Join(t.TempDir(), "act-stand-in")
	if err := os.WriteFile(program, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo 'act version 0.2.82'
  exit 0
fi
while [ "$#" -gt 0 ]; do
  case "$1" in
    --artifact-server-path) shift; artifacts=$1 ;;
    --artifact-server-addr) shift; address=$1 ;;
    --eventpath) shift; event=$1 ;;
    --secret-file) shift; secrets=$1 ;;
  esac
  shift
done
test -d "$artifacts" && test "$address" = 127.0.0.1 && test -s "$event" &&
grep -qx 'GITHUB_TOKEN=' "$secrets" || exit 45
printf '%s\n' '{"job":"Compatibility CI/Shard alpha-1","jobID":"dynamic","matrix":{"shard":"alpha"},"msg":"only alpha","raw_output":true,"stage":"Main","stepID":["execute"],"stepResult":"success"}'
printf '%s\n' '{"job":"Compatibility CI/Shard beta-2","jobID":"dynamic","matrix":{"shard":"beta"},"msg":"only beta","raw_output":true,"stage":"Main","stepID":["execute"],"stepResult":"success"}'
`), 0o700); err != nil {
		t.Fatal(err)
	}
	runCompatibility(t, program, workspace, checkout, commit)
}

func runCompatibility(t *testing.T, program, workspace, checkout, commit string) {
	t.Helper()
	runner := newTestRunner(t, program, workspace, time.Minute)
	recorded := newRecorder()
	req := &linkv1.RunAction{FolderTarget: inWorktree(), RunId: compatibilityRun, CheckoutPath: checkout, File: compatibilityFile, Commit: commit, Branch: "main"}
	if got := runner.Run(req, recorded.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %s", got)
	}
	if ended := recorded.wait(t, 15*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("run ended with %v", ended)
	}
	jobs := map[string]uint32{}
	for _, event := range recorded.snapshot() {
		for index, job := range event.GetActionRunStarted().GetJobs() {
			if job.GetId() == "dynamic" {
				jobs[job.GetName()] = event.GetActionRunStarted().GetJobOffset() + uint32(index)
			}
		}
	}
	if len(jobs) != 2 {
		t.Fatalf("expanded matrix = %v, want two jobs", jobs)
	}
	for name, index := range jobs {
		log := readStepLog(t, runner, compatibilityRun, index, 0)
		if strings.Contains(log, "alpha") == strings.Contains(log, "beta") || !strings.Contains(strings.ToLower(name), strings.TrimSpace(strings.TrimPrefix(log, "only "))) {
			t.Errorf("job %q has log %q", name, log)
		}
	}
}

func TestCompatibilityEventCarriesTypedInputs(t *testing.T) {
	workflowFile, err := os.ReadFile("testdata/compatibility/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	workflow := Parse(compatibilityFile, workflowFile)
	c := &run{
		scratch: t.TempDir(),
		branch:  "main",
		commit:  strings.Repeat("1", 40),
		request: &linkv1.RunAction{FolderTarget: inWorktree(), EventName: "workflow_dispatch", Attempt: 2,
			EventPayload: []byte(`{"inputs":{"publish":true,"count":3}}`)},
	}
	event, payload, args, err := c.event(workflow)
	if err != nil {
		t.Fatal(err)
	}
	if event != "workflow_dispatch" || string(payload) !=
		`{"inputs":{"count":3,"mode":"full","publish":"true"},"ref":"refs/heads/main"}` {
		t.Fatalf("event = %s, payload = %s", event, payload)
	}
	flags := strings.Join(args, "\n")
	for _, expected := range []string{"--input\ncount=3", "--input\nmode=full", "--input\npublish=true", "--env\nGITHUB_RUN_ATTEMPT=2"} {
		if !strings.Contains(flags, expected) {
			t.Errorf("runner args are missing %q in %v", expected, args)
		}
	}
	c.request.EventPayload = []byte(`{"inputs":{"publish":"true"}}`)
	if _, _, _, err := c.event(workflow); err == nil {
		t.Fatal("a string was accepted for a boolean input")
	}
}

func TestCompatibilityRunnerUsesTheRegisteredFoldersToken(t *testing.T) {
	workspace, checkout, commit := compatibilityCheckout(t)
	program := filepath.Join(t.TempDir(), "act-stand-in")
	if err := os.WriteFile(program, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo 'act version 0.2.82'
  exit 0
fi
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--secret-file" ]; then
    shift
    test "$(cat "$1")" = GITHUB_TOKEN=fixture-token || exit 1
    test -z "${GITHUB_TOKEN:-}" || exit 1
    exit 0
  fi
  shift
done
exit 1
`), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := newTestRunner(t, program, workspace, time.Minute)
	const folder = "018f0c11-1111-7111-8111-111111111112"
	runner.opts.Env = append(runner.opts.Env, "GITHUB_TOKEN=wrong-token")
	runner.opts.Token = func(_ context.Context, folderID string) (string, error) {
		if folderID != folder {
			return "", fmt.Errorf("unknown folder %q", folderID)
		}
		return "fixture-token", nil
	}
	recorded := newRecorder()
	req := &linkv1.RunAction{FolderTarget: inWorktree(), RunId: compatibilityRun, CheckoutPath: checkout, File: compatibilityFile,
		Commit: commit, Branch: "main", FolderId: folder, EventName: "push"}
	if got := runner.Run(req, recorded.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %s", got)
	}
	if ended := recorded.wait(t, 15*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("run ended with %v", ended)
	}
}

func TestCompatibilityRefusesDeploymentJobs(t *testing.T) {
	workflow := Parse(compatibilityFile, []byte(`on: push
jobs:
  external:
    uses: example/other/.github/workflows/deploy.yml@v1
  protected:
    environment: production
    steps:
      - run: exit 0
  federated:
    permissions:
      id-token: write
    steps:
      - run: exit 0
`))
	for i, want := range []string{"uses", "environment", "permissions.id-token"} {
		if got := workflow.Jobs[i].Refused; got != want {
			t.Errorf("job %s was refused for %q, want %q", workflow.Jobs[i].ID, got, want)
		}
	}
}
