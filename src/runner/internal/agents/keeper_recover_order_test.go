package agents

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestKeeperRecoverClaimsKeptWorkerFirst checks finding 2 of the review of the runner's agent supervisor in
// stage 1. A lead works in its worktree, and a worker works beside it in the same worktree, each
// in a keeper. While no runner runs, the lead's keeper ends. The next runner ends the lead's start
// with "runner restarted", and its release would remove the clean worktree. The worker's keeper
// still runs, so the runner must claim the worker's folder before it seals the lead's start,
// whatever the order of the journals. The lead's start identifier is chosen so that its journal
// comes first.
func TestKeeperRecoverClaimsKeptWorkerFirst(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	t.Cleanup(func() {
		if EndAgentsMain(root) != 0 {
			t.Error("a keeper of the test did not end")
		}
	})
	git := &runnerFixture{ctx: ctx, root: root}
	main := git.repo(t, "main")
	exclude := filepath.Join(main, ".git", "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil ||
		os.WriteFile(exclude, []byte("lead-started\nworker-started\nstay\n"), 0o600) != nil {
		t.Fatal("ignore the scripted agents' markers")
	}
	git.git(t, main, "commit", "--quiet", "--allow-empty", "-m", "The first commit.")
	first := git.git(t, main, "rev-parse", "HEAD")
	workspace := filepath.Join(root, "workspace")

	const workerStart = "start-worker"
	journal := func(id string) string { return fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))) }
	var leadStart string
	for i := 0; leadStart == ""; i++ {
		if id := fmt.Sprintf("start-lead-%d", i); journal(id) < journal(workerStart) {
			leadStart = id
		}
	}
	launches := map[string]adapterLaunch{
		leadStart: build.launch(t, root, "lead.json", "fixture", acpAutoScript().turn(runnerGoal).mark("lead-started").
			reply(acpFields{"stopReason": "end_turn"}).wait("stay")),
		workerStart: build.launch(t, root, "worker.json", "fixture", acpAutoScript().turn(runnerGoal).mark("worker-started").
			reply(acpFields{"stopReason": "end_turn"}).wait("stay")),
	}
	buffer := &keeperBuffer{}
	open := func(run string) (*Runner, context.CancelFunc) {
		t.Helper()
		runCtx, stop := context.WithCancel(context.Background())
		r, err := New(runCtx, Options{
			StateDir: root, Workspace: workspace, Limit: 4, HelperExecutable: build.helper, RunID: run, Keepers: true,
			Env:    []string{"HOME=" + root, "XDG_CONFIG_HOME=" + root, "PATH=/usr/bin:/bin"},
			Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
			Launch: func(_ context.Context, start string, _ *linkv1.StartAgent) (adapterLaunch, error) {
				return launches[start], nil
			},
			Emit: buffer.emit,
		})
		if err != nil {
			stop()
			t.Fatal("the runner's runner did not open")
		}
		buffer.mu.Lock()
		buffer.runner = r
		buffer.mu.Unlock()
		if err := r.Recover(ctx); err != nil {
			stop()
			t.Fatalf("the runner's runner did not recover: %v", err)
		}
		return r, stop
	}
	marker := func(dir, name string) {
		t.Helper()
		if !guardFixtureWait(ctx, func() bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }) {
			t.Fatalf("the scripted agent did not reach %s", name)
		}
	}
	shutdown := func(r *Runner, stop context.CancelFunc) {
		t.Helper()
		done, end := context.WithTimeout(ctx, 10*time.Second)
		defer end()
		if err := r.Shutdown(done); err != nil {
			t.Fatalf("the runner did not end: %v", err)
		}
		stop()
	}

	firstRunner, stopFirst := open("runner-run-one")
	branch, point := "lgtm/project-hhhhhh", "main"
	lead := runnerStartCommand("lead", leadStart, main, &first)
	lead.GetStartAgent().WorktreeBranch, lead.GetStartAgent().WorktreeStartPoint = &branch, &point
	if outcome := run(t, ctx, firstRunner, lead); outcome != runnerDone {
		t.Fatalf("the lead's start ended with %s", outcome)
	}
	path := filepath.Join(workspace, worktreesFolder, "lead")
	marker(path, "lead-started")
	worker := runnerStartCommand("worker-1", workerStart, path, &first)
	shared := "lead"
	worker.GetStartAgent().SharedClaimAgentId = &shared
	if outcome := run(t, ctx, firstRunner, worker); outcome != runnerDone {
		t.Fatalf("the worker's start ended with %s", outcome)
	}
	marker(path, "worker-started")
	leadRecord, err := readGuardJournal(firstRunner.journalPath(leadStart))
	if err != nil || !leadRecord.kept() {
		t.Fatal("the lead's start has no keeper")
	}
	workerRecord, err := readGuardJournal(firstRunner.journalPath(workerStart))
	if err != nil || !workerRecord.kept() {
		t.Fatal("the worker's start has no keeper")
	}
	shutdown(firstRunner, stopFirst)

	// The lead's keeper ends while no runner runs. The worker's keeper stays.
	if !endKeeperProcess(leadRecord) || !guardFixtureWait(ctx, func() bool { return !keeperAlive(leadRecord) }) {
		t.Fatal("the lead's keeper did not end")
	}
	if !keeperAlive(workerRecord) {
		t.Fatal("the worker's keeper ended with the lead's")
	}

	secondRunner, stopSecond := open("runner-run-two")
	defer shutdown(secondRunner, stopSecond)
	ended := buffer.wait(t, ctx, "the end of the lead", func(e *linkv1.Event) bool {
		return e.GetAgentEnded().GetStartId() == leadStart || e.GetAgentStartFailed().GetStartId() == leadStart
	})
	if ended.GetAgentEnded().GetWorktreeRemoved() || ended.GetAgentStartFailed().GetWorktreeRemoved() {
		t.Fatal("the lead's end removed the worktree in which a kept worker works")
	}
	requireFolder(t, path, true)
	var inventory []*linkv1.HeldAgentStart
	if secondRunner.WithInventory(func(starts *linkv1.AgentStarts) error { inventory = starts.GetStarts(); return nil }) != nil {
		t.Fatal("read the second client's inventory")
	}
	living := false
	for _, start := range inventory {
		living = living || start.GetStartId() == workerStart && start.GetProcessAlive()
	}
	if !living {
		t.Fatal("the second client did not hold the kept worker as living")
	}
}
