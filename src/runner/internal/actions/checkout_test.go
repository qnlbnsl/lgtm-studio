package actions

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// stepsOf returns the steps of a job of a prepared file.
func stepsOf(t *testing.T, prepared []byte, job string) []map[string]any {
	t.Helper()
	var doc struct {
		Jobs map[string]struct {
			Steps []map[string]any `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(prepared, &doc); err != nil {
		t.Fatalf("the prepared file does not parse: %v\n%s", err, prepared)
	}
	return doc.Jobs[job].Steps
}

// A step that checks out the run's own repository keeps only its path, whatever its ref,
// fetch-depth and token say, so that the runner copies the run's worktree. A checkout of another
// repository and every other action stay as they are.
func TestLocalCheckoutUsesTheWorktree(t *testing.T) {
	t.Parallel()
	workflow := Parse(".github/workflows/ci.yml", []byte(`on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - name: Own with ref
        uses: actions/checkout@v4
        with:
          ref: ${{ github.event.pull_request.head.sha }}
          fetch-depth: 0
          token: ${{ secrets.PUSH_TOKEN }}
          persist-credentials: false
      - uses: Actions/Checkout@11bd71901bbe5b1630ceea73d27597364c9af683
        with:
          repository: ${{ github.repository }}
          path: app
          fetch-depth: 2
      - uses: actions/checkout@v4
        with:
          repository: Acme/Shop
          ref: main
      - uses: actions/checkout@v4
        with:
          repository: acme/tools
          ref: main
          path: tools
      - uses: actions/setup-node@v4
        with:
          ref: main
      - uses: actions/checkout
        with:
          ref: main
      - uses: actions/checkout@v4
`))
	if changed := workflow.LocalCheckout("acme/shop"); changed != 4 {
		t.Errorf("LocalCheckout changed %d steps, want 4", changed)
	}
	prepared, err := workflow.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	steps := stepsOf(t, prepared, "build")
	if len(steps) != 7 {
		t.Fatalf("the prepared job has %d steps, want 7:\n%s", len(steps), prepared)
	}
	want := []map[string]any{
		{"name": "Own with ref", "uses": "actions/checkout@v4"},
		{"uses": "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683", "with": map[string]any{"path": "app"}},
		{"uses": "actions/checkout@v4"},
		{"uses": "actions/checkout@v4", "with": map[string]any{"repository": "acme/tools", "ref": "main", "path": "tools"}},
		{"uses": "actions/setup-node@v4", "with": map[string]any{"ref": "main"}},
		{"uses": "actions/checkout", "with": map[string]any{"ref": "main"}},
		{"uses": "actions/checkout@v4"},
	}
	for i := range want {
		if canonical(steps[i]) != canonical(want[i]) {
			t.Errorf("step %d = %s, want %s", i, canonical(steps[i]), canonical(want[i]))
		}
	}
	// The listing of the file still shows the step as the file writes it.
	if uses := workflow.File.GetJobs()[0].GetSteps()[1].GetUses(); uses != "Actions/Checkout@11bd71901bbe5b1630ceea73d27597364c9af683" {
		t.Errorf("the listed step uses %q", uses)
	}
}

// The run's repository is the server's owner/name, or "local/" and the checkout folder's name when
// the server sent none that GitHub would allow.
func TestRunRepositoryFallsBackToTheFolder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ sent, main, want string }{
		{"acme/shop", "/work/shop", "acme/shop"},
		{"local/shop", "/work/other", "local/shop"},
		{"", "/work/My Shop", "local/My-Shop"},
		{"acme/shop/extra", "/work/shop", "local/shop"},
		{"acme/sh op", "/work/shop", "local/shop"},
		{"", "/", "local/repository"},
	} {
		if got := runRepository(c.sent, c.main); got != c.want {
			t.Errorf("runRepository(%q, %q) = %q, want %q", c.sent, c.main, got, c.want)
		}
	}
}

// A job's name that refers to its matrix shows the values of each combination in place of the
// expression, without the values appended a second time. Any other name of a matrix job has them
// appended, and a name with an expression that only the runner can evaluate is the job's key.
func TestJobNamesSubstituteTheMatrix(t *testing.T) {
	t.Parallel()
	combo := map[string]any{"os": "linux", "node": 22, "config": map[string]any{"name": "fast"}}
	for _, c := range []struct {
		name   string
		matrix map[string]any
		want   string
	}{
		{"Test ${{ matrix.os }}", combo, "Test linux"},
		{"Test ${{matrix.os}} on ${{ matrix['node'] }}", combo, "Test linux on 22"},
		{"Test ${{\n  matrix.config.name\n}}", combo, "Test fast"},
		{"Test ${{ matrix.missing }}", combo, "Test "},
		{"Test", combo, `Test ({"name":"fast"}, 22, linux)`},
		{"Test ${{ inputs.mode }}", combo, `test ({"name":"fast"}, 22, linux)`},
		{"Lint", nil, "Lint"},
		{"Lint ${{ inputs.mode }}", nil, "test"},
	} {
		if got := jobName(Job{ID: "test", Name: c.name}, c.matrix); got != c.want {
			t.Errorf("jobName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	// The plan of a run names each combination of a static matrix.
	workflow := Parse(".github/workflows/m.yml", []byte(`on: push
jobs:
  test:
    name: Test ${{ matrix.part }}
    strategy:
      matrix:
        part: [1, 2]
    steps:
      - run: echo part
`))
	c := &run{}
	plan, reason := c.makePlan(workflow)
	if reason != "" || len(plan) != 2 || plan[0].GetName() != "Test 1" || plan[1].GetName() != "Test 2" {
		t.Errorf("the plan is %v (%q), want the jobs Test 1 and Test 2", plan, reason)
	}
}

// A file whose triggers all lack a local context, such as a listener of workflow_run, is listed with
// each trigger as an unsupported key, and a run of it is refused with the trigger named.
func TestUnsupportedTriggersAreListed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		on   string
		want []string
	}{
		{"on:\n  workflow_run:\n    workflows: [CI]\n    types: [completed]\n", []string{"on.workflow_run"}},
		{"on: [workflow_call, issues]\n", []string{"on.workflow_call", "on.issues"}},
		{"on: release\n", []string{"on.release"}},
		{"on:\n  push:\n  workflow_run:\n    workflows: [CI]\n", []string{"on.workflow_run"}},
		{"on: [repository_dispatch, issues]\n", []string{"on.issues"}},
		{"on: repository_dispatch\n", nil},
		{"on: [workflow_dispatch]\n", nil},
	} {
		workflow := Parse(".github/workflows/w.yml", []byte(c.on+"jobs:\n  a:\n    steps:\n      - run: exit 0\n"))
		var got []string
		for _, entry := range workflow.File.GetUnsupported() {
			if strings.HasPrefix(entry, "on.") {
				got = append(got, entry)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("the file %q lists %v as unsupported, want %v", c.on, got, c.want)
		}
	}

	workspace, checkout, _ := compatibilityCheckout(t)
	path := filepath.Join(checkout, ".github", "workflows", "listener.yml")
	if err := os.WriteFile(path, []byte("on:\n  workflow_run:\n    workflows: [CI]\njobs:\n  a:\n    steps:\n      - run: exit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, checkout, "add", "-A")
	gitCommand(t, checkout, "commit", "--quiet", "-m", "listener")
	program := filepath.Join(t.TempDir(), "act-stand-in")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'act version 0.2.82'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := newTestRunner(t, program, workspace, time.Minute)
	recorded := newRecorder()
	req := approvedRun(t, compatibilityRun, checkout, gitCommand(t, checkout, "rev-parse", "HEAD"), ".github/workflows/listener.yml")
	req.Branch = "main"
	if got := runner.Run(req, recorded.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("run outcome = %s", got)
	}
	ended := recorded.wait(t, 15*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != "The action requires the unsupported trigger workflow_run." {
		t.Fatalf("the run of the listener ended with %v", ended)
	}
}

// On the pinned runner, a step that checks out the run's own repository with a ref, the whole
// history and a token works without a GitHub token and without a fetch: the next step reads a file
// of the run's commit. The repository's remote is a local path, and the run names the repository
// that the server sent.
func TestPinnedActChecksOutTheWorktree(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	workspace := t.TempDir()
	remote := filepath.Join(workspace, "remote.git")
	repo := filepath.Join(workspace, "repo")
	for _, dir := range []string{remote, filepath.Join(repo, ".github", "workflows")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gitCommand(t, remote, "init", "--quiet", "--bare")
	files := map[string]string{
		"marker.txt": "from the worktree\n",
		".github/workflows/checkout.yml": `on: push
jobs:
  read:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          ref: ${{ github.event.pull_request.head.sha }}
          fetch-depth: 0
          token: ${{ secrets.PUSH_TOKEN }}
      - run: echo "repository=$GITHUB_REPOSITORY owner=${{ github.repository_owner }}"; git rev-parse HEAD; cat marker.txt
`,
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitCommand(t, repo, "init", "--quiet")
	gitCommand(t, repo, "remote", "add", "origin", remote)
	gitCommand(t, repo, "add", "-A")
	gitCommand(t, repo, "commit", "--quiet", "-m", "checkout")
	commit := gitCommand(t, repo, "rev-parse", "HEAD")
	r := newTestRunner(t, program, workspace, time.Minute)
	rec := newRecorder()
	id := newActionRunID()
	req := approvedRun(t, id, repo, commit, ".github/workflows/checkout.yml")
	req.Branch, req.Repository = "main", "local/shop"
	outcome := r.Run(req, rec.emit)
	if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome = %v, want done", outcome)
	}
	if ended := rec.wait(t, 90*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("end = %v, want passed; checkout log %q, step log %q", ended, readStepLog(t, r, id, 0, 0), readStepLog(t, r, id, 0, 1))
	}
	if got := readStepLog(t, r, id, 0, 1); !strings.Contains(got, "repository=local/shop owner=local") || !strings.Contains(got, "from the worktree") || !strings.Contains(got, commit) {
		t.Errorf("log of the step after the checkout = %q", got)
	}
}
