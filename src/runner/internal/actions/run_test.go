package actions

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

// The tests that run the pinned release of nektos/act skip without it. Each run of the fixture takes
// about a second.

// pinnedAct returns the pinned runner of the machine, or skips the test.
func pinnedAct(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("act")
	if err != nil {
		t.Skip("the machine has no act")
	}
	cmd := exec.Command(path, "--version")
	cmd.Env = []string{"ACT_DISABLE_VERSION_CHECK=1", "PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "act version "+PinnedVersion {
		t.Skipf("act is not version %s: %q", PinnedVersion, out)
	}
	return path
}

// recorder keeps the reports of the runner and announces the end of a run.
type recorder struct {
	mu     sync.Mutex
	events []*linkv1.Event
	ended  chan *linkv1.ActionRunEnded
}

func newRecorder() *recorder { return &recorder{ended: make(chan *linkv1.ActionRunEnded, 4)} }

func (r *recorder) emit(_ context.Context, event *linkv1.Event) (uint64, error) {
	r.mu.Lock()
	r.events = append(r.events, event)
	n := uint64(len(r.events))
	r.mu.Unlock()
	if ended := event.GetActionRunEnded(); ended != nil {
		r.ended <- ended
	}
	return n, nil
}

func (r *recorder) wait(t *testing.T, limit time.Duration) *linkv1.ActionRunEnded {
	t.Helper()
	select {
	case ended := <-r.ended:
		return ended
	case <-time.After(limit):
		t.Fatalf("the run did not end within %s", limit)
		return nil
	}
}

func (r *recorder) snapshot() []*linkv1.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*linkv1.Event(nil), r.events...)
}

// steps returns the last state of each step that a report changed, by job and step.
func (r *recorder) steps() map[[2]uint32]*linkv1.ActionStepChanged {
	out := make(map[[2]uint32]*linkv1.ActionStepChanged)
	for _, event := range r.snapshot() {
		if changed := event.GetActionStepChanged(); changed != nil {
			out[[2]uint32{changed.GetJob(), changed.GetStep()}] = changed
		}
	}
	return out
}

func gitCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = testgit.Env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// fixture makes the workspace with the fixture repository, committed, and returns the workspace,
// the repository and its commit.
func fixture(t *testing.T) (string, string, string) {
	t.Helper()
	workspace := t.TempDir()
	repo := filepath.Join(workspace, "repo")
	if err := os.CopyFS(repo, os.DirFS(filepath.Join("testdata", "fixture"))); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(repo, ".github", "actions", "greet"), os.DirFS(filepath.Join("testdata", "greet"))); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "init", "--quiet")
	gitCommand(t, repo, "add", "-A")
	gitCommand(t, repo, "commit", "--quiet", "-m", "fixture")
	return workspace, repo, gitCommand(t, repo, "rev-parse", "HEAD")
}

func newTestRunner(t *testing.T, program, workspace string, minute time.Duration) *Runner {
	t.Helper()
	r, err := New(Options{
		StateDir: t.TempDir(), Workspace: workspace, Program: program,
		Env:                []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "LGTM_SECRET=x"},
		Minute:             minute,
		StopGrace:          500 * time.Millisecond,
		Tick:               50 * time.Millisecond,
		ExtraArgs:          []string{"--action-offline-mode"},
		DisableToolInstall: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Shutdown)
	return r
}

func readStepLog(t *testing.T, r *Runner, id string, job, step uint32) string {
	t.Helper()
	part, err := ReadLog(LogsRoot(r.opts.StateDir), &linkv1.ReadActionLog{RunId: id, Job: job, Step: step, Length: MaxLogRead})
	if err != nil {
		t.Fatalf("log of job %d step %d: %v", job, step, err)
	}
	return string(part.Data)
}

// The Unix runner reaps processes by LGTM_RUN_ID across the host, even in other workspaces.
func newActionRunID() string {
	var id [16]byte
	rand.Read(id[:])
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func approvedRun(t *testing.T, id, checkout, commit, file string) *linkv1.RunAction {
	t.Helper()
	return &linkv1.RunAction{
		RunId: id, FolderTarget: inWorktree(), CheckoutPath: checkout, Commit: commit,
		File: file, WorkflowSha256: approvedDigest(t, checkout, file),
	}
}

func approvedDigest(t *testing.T, checkout, file string) string {
	t.Helper()
	list, err := List(checkout)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range list.GetActions() {
		if entry.GetPath() == file && entry.GetWorkflowSha256() != "" {
			return entry.GetWorkflowSha256()
		}
	}
	t.Fatalf("Missing workflow digest for %s", file)
	return ""
}

// TestPinnedActFixture runs the fixture's check on the pinned release. It confirms what the design
// names: the temporary worktree of the commit, the run's variables, expressions, a matrix that runs
// each of its jobs, needs with an output, a published action, env, continue-on-error, the logs of
// each step, the JUnit counts, and the removal of the worktree after the run (check F2).
func TestPinnedActFixture(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	rec := newRecorder()
	id := newActionRunID()
	r.opts.ExtraArgs = []string{"--local-repository", "example/greet@v1=" + filepath.Join(workspace, worktreesFolder, id, ".github", "actions", "greet")}
	req := approvedRun(t, id, repo, commit, ".github/workflows/check.yml")
	req.Branch = "feature/x"
	outcome := r.Run(req, rec.emit)
	if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome = %v, want done", outcome)
	}
	ended := rec.wait(t, 90*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("end = %v, want passed, action log = %q", ended, readStepLog(t, r, id, 0, 4))
	}
	if tests := ended.GetTests(); tests.GetPassed() != 3 || tests.GetSkipped() != 1 || tests.GetFailed() != 0 {
		t.Errorf("tests = %v, want 3 passed and 1 skipped", tests)
	}
	events := rec.snapshot()
	started := events[0].GetActionRunStarted()
	if started == nil || events[len(events)-1].GetActionRunEnded() == nil {
		t.Fatalf("the reports do not begin with the plan and end with the end: %v", events)
	}
	var names []string
	for _, job := range started.GetJobs() {
		names = append(names, job.GetName())
	}
	if strings.Join(names, "|") != "Build|test (1)|test (2)" || len(started.GetJobs()[0].GetSteps()) != 6 {
		t.Fatalf("plan = %v", started.GetJobs())
	}
	steps := rec.steps()
	for key, changed := range steps {
		want := linkv1.RunState_RUN_STATE_PASSED
		if key == [2]uint32{0, 3} {
			want = linkv1.RunState_RUN_STATE_FAILED
		}
		if changed.GetState() != want {
			t.Errorf("job %d step %d = %v, want %v", key[0], key[1], changed.GetState(), want)
		}
	}
	if len(steps) != 8 {
		t.Errorf("%d steps changed, want 8", len(steps))
	}
	facts := readStepLog(t, r, id, 0, 1)
	if !strings.Contains(facts, "facts ci=true sha="+commit+" ref=feature/x pager=cat") || !strings.Contains(facts, "checked out") {
		t.Errorf("log of the facts = %q", facts)
	}
	if got := readStepLog(t, r, id, 0, 4); !strings.Contains(got, "greeting owner") {
		t.Errorf("log of the published action = %q", got)
	}
	for job, n := range map[uint32]string{1: "1", 2: "2"} {
		if got := readStepLog(t, r, id, job, 0); !strings.Contains(got, "matrix "+n+" got hello-world") {
			t.Errorf("log of the matrix job %d = %q", job, got)
		}
	}
	if fileExists(filepath.Join(workspace, worktreesFolder, id)) || strings.Contains(gitCommand(t, repo, "worktree", "list"), id) {
		t.Errorf("the temporary worktree stays")
	}
	if fileExists(filepath.Join(r.runsRoot(), id)) {
		t.Errorf("the scratch folder stays")
	}
	waitFor(t, func() bool { return !fileExists(r.recordPath(id)) }, "the record of the run stays")
}

// TestPinnedActFailuresAndRefusal checks check F3 on the machine: a failing test gives a failed run
// with its failure, a failing step reports its exit code and skips the steps after it, and a job with
// services is refused at its start, naming the key, with the job that needs it skipped.
func TestPinnedActFailuresAndRefusal(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	rec := newRecorder()
	id := newActionRunID()
	req := approvedRun(t, id, repo, commit, ".github/workflows/edge.yml")
	req.Branch = "main"
	r.Run(req, rec.emit)
	ended := rec.wait(t, 90*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_FAILED || !strings.Contains(ended.GetReason(), "services") {
		t.Fatalf("end = %v, want failed naming services", ended)
	}
	tests := ended.GetTests()
	if tests.GetPassed() != 1 || tests.GetFailed() != 1 || len(tests.GetFailures()) != 1 {
		t.Fatalf("tests = %v", tests)
	}
	if failure := tests.GetFailures()[0]; failure.GetName() != "pkg.TestBad" || failure.GetFile() != "pkg/bad_test.go" || failure.GetMessage() != "want 2, got 3" {
		t.Errorf("failure = %v", failure)
	}
	steps := rec.steps()
	if exit := steps[[2]uint32{0, 2}]; exit.GetState() != linkv1.RunState_RUN_STATE_FAILED || exit.ExitCode == nil || exit.GetExitCode() != 7 {
		t.Errorf("the failing step = %v, want failed with 7", exit)
	}
	for _, key := range [][2]uint32{{0, 3}, {1, 0}, {2, 0}} {
		if steps[key].GetState() != linkv1.RunState_RUN_STATE_SKIPPED {
			t.Errorf("job %d step %d = %v, want skipped", key[0], key[1], steps[key])
		}
	}
	if got := readStepLog(t, r, id, 0, 2); !strings.Contains(got, "exit status 7") {
		t.Errorf("log of the failing step = %q", got)
	}
}

// TestPinnedActCancellation checks that Cancel stops a running step with its whole process group,
// also a process that the step left in the background, and that the run ends cancelled.
func TestPinnedActCancellation(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	rec := newRecorder()
	id := newActionRunID()
	r.Run(approvedRun(t, id, repo, commit, ".github/workflows/slow.yml"), rec.emit)
	waitFor(t, func() bool { return len(r.runProcesses(id, "")) >= 3 }, "the step's processes did not start")
	if outcome := r.Cancel(&linkv1.CancelActionRun{RunId: id}); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("cancel = %v", outcome)
	}
	ended := rec.wait(t, 30*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_CANCELLED {
		t.Fatalf("end = %v, want cancelled", ended)
	}
	waitFor(t, func() bool { return len(r.runProcesses(id, "")) == 0 }, "a process of the run outlived the cancellation")
	steps := rec.steps()
	if steps[[2]uint32{0, 0}].GetState() != linkv1.RunState_RUN_STATE_CANCELLED || steps[[2]uint32{0, 1}].GetState() != linkv1.RunState_RUN_STATE_SKIPPED {
		t.Errorf("steps = %v", steps)
	}
}

// TestPinnedActTimeLimit checks that a job over its timeout-minutes is stopped with its processes,
// and that the run fails naming the limit. A minute of the test is 100 milliseconds, so the job's
// limit of 10 minutes is one second.
func TestPinnedActTimeLimit(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, 100*time.Millisecond)
	rec := newRecorder()
	id := newActionRunID()
	begun := time.Now()
	r.Run(approvedRun(t, id, repo, commit, ".github/workflows/slow.yml"), rec.emit)
	ended := rec.wait(t, 30*time.Second)
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_FAILED || ended.GetReason() != "The job slow ran longer than its limit of 10 minutes." {
		t.Fatalf("end = %v", ended)
	}
	if elapsed := time.Since(begun); elapsed > 20*time.Second {
		t.Errorf("the run took %s", elapsed)
	}
	waitFor(t, func() bool { return len(r.runProcesses(id, "")) == 0 }, "a process of the run outlived its time limit")
}

// TestRunRefusesWithoutThePinnedRunner checks that a machine without the pinned release refuses a
// run, and reports it errored with the reason.
func TestRunRefusesWithoutThePinnedRunner(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	other := filepath.Join(folder, "act")
	if err := os.WriteFile(other, []byte("#!/bin/sh\necho 'act version 0.2.80'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for program, reason := range map[string]string{other: reasonWrongProgram, filepath.Join(folder, "absent"): reasonNoProgram} {
		r, err := New(Options{StateDir: t.TempDir(), Workspace: t.TempDir(), Program: program})
		if err != nil {
			t.Fatal(err)
		}
		rec := newRecorder()
		outcome := r.Run(&linkv1.RunAction{FolderTarget: inWorktree(), RunId: testRunID, CheckoutPath: folder, Commit: strings.Repeat("a", 40), File: ".github/workflows/a.yml"}, rec.emit)
		if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
			t.Errorf("%s: outcome = %v, want failed", program, outcome)
		}
		if ended := rec.wait(t, 10*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != reason {
			t.Errorf("%s: end = %v, want errored with %q", program, ended, reason)
		}
		r.Shutdown()
	}
}

// TestRestartReportsACutRun checks that a run that a stop of the runner cut off is reported errored
// by the next runner, and that its temporary worktree is removed.
func TestRestartReportsACutRun(t *testing.T) {
	t.Parallel()
	id := newActionRunID()
	state, workspace := t.TempDir(), t.TempDir()
	worktree := filepath.Join(workspace, worktreesFolder, id)
	if err := os.MkdirAll(worktree, 0o700); err != nil {
		t.Fatal(err)
	}
	first, err := New(Options{StateDir: state, Workspace: workspace, StopGrace: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.saveRecord(&record{RunID: id, Worktree: worktree, Scratch: filepath.Join(first.runsRoot(), id)}); err != nil {
		t.Fatal(err)
	}
	first.Shutdown()
	second, err := New(Options{StateDir: state, Workspace: workspace, StopGrace: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Shutdown()
	rec := newRecorder()
	second.Bind(context.Background(), rec.emit)
	ended := rec.wait(t, 10*time.Second)
	if ended.GetRunId() != id || ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != reasonRunnerStopped {
		t.Fatalf("end = %v", ended)
	}
	waitFor(t, func() bool { return !fileExists(second.recordPath(id)) && !fileExists(worktree) }, "the record or the worktree stays")
}

// TestRecordedOutputOfThePinnedRelease reads the output that the pinned release wrote for the
// prepared copy of edge.yml, without the runner: the plan's steps by the runner's identifiers, the
// exit status that follows a failure, and the steps that never ran.
func TestRecordedOutputOfThePinnedRelease(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("testdata", "fixture", ".github", "workflows", "edge.yml"))
	if err != nil {
		t.Fatal(err)
	}
	c := &run{id: testRunID, events: newQueue(), keyed: make(map[string]int), runner: &Runner{opts: Options{StopGrace: time.Millisecond}, ctx: context.Background()}}
	if _, reason := c.makePlan(Parse(".github/workflows/edge.yml", data)); reason != "" {
		t.Fatal(reason)
	}
	c.counts = NewCounts(t.TempDir())
	recorded, err := os.Open(filepath.Join("testdata", "act-"+PinnedVersion+"-edge.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer recorded.Close()
	c.read(bufio.NewReader(recorded))
	ended := c.finish(nil)
	c.events.close()
	states := make(map[[2]uint32]*linkv1.ActionStepChanged)
	for {
		event, ok := c.events.pop()
		if !ok {
			break
		}
		if changed := event.GetActionStepChanged(); changed != nil {
			states[[2]uint32{changed.GetJob(), changed.GetStep()}] = changed
		}
	}
	if exit := states[[2]uint32{0, 2}]; exit.GetState() != linkv1.RunState_RUN_STATE_FAILED || exit.GetExitCode() != 7 {
		t.Errorf("the failing step = %v", exit)
	}
	if states[[2]uint32{0, 1}].GetState() != linkv1.RunState_RUN_STATE_PASSED || states[[2]uint32{0, 3}].GetState() != linkv1.RunState_RUN_STATE_SKIPPED {
		t.Errorf("steps of the failing job = %v, %v", states[[2]uint32{0, 1}], states[[2]uint32{0, 3}])
	}
	if ended.GetOutcome() != linkv1.RunState_RUN_STATE_FAILED || !strings.Contains(ended.GetReason(), "services") {
		t.Errorf("end = %v", ended)
	}
}

func waitFor(t *testing.T, ok func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(message)
}

// After a restore, the next command can arrive before the cancelled run
// has drained its reports. The link must still be free to number them.
func TestPinnedActAfterRestoreCancellation(t *testing.T) {
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	old, next := newRecorder(), newRecorder()
	slow := approvedRun(t, newActionRunID(), repo, commit, ".github/workflows/slow.yml")
	follow := approvedRun(t, newActionRunID(), repo, commit, ".github/workflows/slow.yml")
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	defer release()
	r.Run(slow, func(ctx context.Context, e *linkv1.Event) (uint64, error) {
		<-held
		return old.emit(ctx, e)
	})
	waitFor(t, func() bool { return len(r.runProcesses(slow.RunId, "")) >= 3 }, "the slow step did not start")
	r.Cancel(&linkv1.CancelActionRun{RunId: slow.RunId})
	if outcome := r.Run(follow, next.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("next command was refused: %v", outcome)
	}
	release()
	if end := old.wait(t, 30*time.Second); end.Outcome != linkv1.RunState_RUN_STATE_CANCELLED {
		t.Fatal(end)
	}
	waitFor(t, func() bool { return len(r.runProcesses(follow.RunId, "")) >= 3 }, "the next step did not start")
	r.Cancel(&linkv1.CancelActionRun{RunId: follow.RunId})
	if end := next.wait(t, 30*time.Second); end.Outcome != linkv1.RunState_RUN_STATE_CANCELLED {
		t.Fatal(end)
	}
}
