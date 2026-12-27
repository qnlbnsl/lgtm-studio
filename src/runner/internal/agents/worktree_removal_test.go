package agents

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// worktreeOf makes the worktree of branch for agent with the checks of a start, and returns its
// path.
func (f worktreeFixture) worktreeOf(t *testing.T, agent, branch string) string {
	t.Helper()
	request := f.request(branch)
	request.AgentId = agent
	checkout, reason := openWorktree(t.Context(), f.workspace, agent, request)
	if checkout == nil {
		t.Fatalf("make the worktree of %s, reason %d", agent, reason)
	}
	_ = checkout.Dir.Close()
	return checkout.Path
}

func requireFolder(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if want && err != nil {
		t.Fatalf("the folder %s must stay", path)
	}
	if !want && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder %s must be gone", path)
	}
}

// TestSprint9WorktreeRemoval checks item C9-1's removal: a clean worktree of the agent's own
// goes, with its ignored files, and its branch keeps the commits. A worktree with an untracked
// file stays. A folder that is not the agent's worktree is never touched.
func TestSprint9WorktreeRemoval(t *testing.T) {
	// Serial. This case changes the shared worktreeGit setting.
	f := newWorktreeFixture(t)
	exclude := filepath.Join(f.lead, ".git", "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil || os.WriteFile(exclude, []byte("build/\n"), 0o600) != nil {
		t.Fatal("ignore the build folder")
	}

	t.Run("a clean worktree is removed and its branch stays", func(t *testing.T) {
		// Serial. Each case updates the same repository and its worktree list.
		path := f.worktreeOf(t, "worker-clean", "lgtm/builder-1-aaaaaa")
		f.run(t, path, "commit", "--quiet", "--allow-empty", "-m", "the worker's work")
		commit := f.run(t, path, "rev-parse", "HEAD")
		if os.MkdirAll(filepath.Join(path, "build"), 0o700) != nil ||
			os.WriteFile(filepath.Join(path, "build", "output"), []byte("x"), 0o600) != nil {
			t.Fatal("write an ignored file")
		}
		if !removeWorktree(nil, f.workspace, "worker-clean", path) {
			t.Fatal("a clean worktree with only ignored files must be removed")
		}
		requireFolder(t, path, false)
		if got := f.run(t, f.lead, "rev-parse", "refs/heads/lgtm/builder-1-aaaaaa"); got != commit {
			t.Fatal("the worker's branch must keep its commit after the removal")
		}
		if listed := f.run(t, f.lead, "worktree", "list", "--porcelain"); slices.Contains(strings.Split(listed, "\n"), "worktree "+path) {
			t.Fatal("Git must no longer list the removed worktree")
		}
	})

	t.Run("an untracked file keeps the worktree", func(t *testing.T) {
		// Serial. Each case updates the same repository and its worktree list.
		path := f.worktreeOf(t, "worker-untracked", "lgtm/builder-2-bbbbbb")
		if os.WriteFile(filepath.Join(path, "notes.txt"), []byte("draft"), 0o600) != nil {
			t.Fatal("write an untracked file")
		}
		if removeWorktree(nil, f.workspace, "worker-untracked", path) {
			t.Fatal("a worktree with an untracked file must be kept")
		}
		requireFolder(t, filepath.Join(path, "notes.txt"), true)
	})

	t.Run("only the agent's own folder", func(t *testing.T) {
		// Serial. Each case updates the same repository and its worktree list.
		path := f.worktreeOf(t, "worker-own", "lgtm/builder-3-cccccc")
		if removeWorktree(nil, f.workspace, "worker-other", path) {
			t.Fatal("the worktree of another agent must not be removed")
		}
		if removeWorktree(nil, f.workspace, "worker-own", f.lead) || removeWorktree(nil, f.workspace, "worker-own", "") {
			t.Fatal("a folder outside the workspace's worktrees must not be removed")
		}
		requireFolder(t, path, true)
		requireFolder(t, f.lead, true)

		// A repository of its own at the agent's place is not a worktree of any repository.
		clone := filepath.Join(filepath.Dir(path), "worker-clone")
		if os.Mkdir(clone, 0o700) != nil {
			t.Fatal("make the folder of the separate repository")
		}
		f.run(t, clone, "init", "--quiet")
		if removeWorktree(nil, f.workspace, "worker-clone", clone) {
			t.Fatal("a repository that is not a worktree must not be removed")
		}
		requireFolder(t, clone, true)
		if removeWorktree(nil, f.workspace, "worker-missing", filepath.Join(filepath.Dir(path), "worker-missing")) {
			t.Fatal("a missing folder was not removed by this start")
		}
	})

	t.Run("a removal past its limit is abandoned", func(t *testing.T) {
		// Serial. This case changes the shared worktreeGit setting.
		path := f.worktreeOf(t, "worker-slow", "lgtm/builder-4-dddddd")
		sleep, err := exec.LookPath("sleep")
		if err != nil {
			t.Skip("sleep is not installed")
		}
		script := filepath.Join(t.TempDir(), "git")
		body := "#!/bin/sh\nfor a in \"$@\"; do if [ \"$a\" = remove ]; then exec " + sleep + " 30; fi; done\nexec " + f.git + " \"$@\"\n"
		if os.WriteFile(script, []byte(body), 0o700) != nil {
			t.Fatal("write the slow Git")
		}
		previousGit, previousLimit := worktreeGit, worktreeRemoveLimit
		worktreeGit, worktreeRemoveLimit = func() string { return script }, 300*time.Millisecond
		defer func() { worktreeGit, worktreeRemoveLimit = previousGit, previousLimit }()
		began := time.Now()
		if removeWorktree(nil, f.workspace, "worker-slow", path) {
			t.Fatal("a removal past its limit must count as kept")
		}
		if time.Since(began) > 5*time.Second {
			t.Fatal("the removal did not stop at its limit")
		}
		requireFolder(t, path, true)
	})
}

// TestSprint9WorktreeRepositoryOrder checks that the worktrees of one repository are made and
// removed one at a time, keyed by the repository's common Git folder.
func TestSprint9WorktreeRepositoryOrder(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	lead := f.openLead(t)
	common := f.run(t, f.lead, "rev-parse", "--path-format=absolute", "--git-common-dir")
	unlock, err := folders.LockWorktreeRepository(t.Context(), common)
	if err != nil {
		t.Fatal("take the repository's turn")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	_, err = makeWorktree(ctx, f.workspace, "worker-1", "topic-1", lead)
	cancel()
	if startupReason(err) != linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT {
		t.Fatalf("a worktree must wait for the repository's turn, got %v", err)
	}
	requireFolder(t, filepath.Join(f.workspace, worktreesFolder, "worker-1"), false)

	other, err := folders.LockWorktreeRepository(t.Context(), common+"-other")
	if err != nil {
		t.Fatal("another repository must not wait for this one")
	}
	other()
	unlock()

	path, err := makeWorktree(t.Context(), f.workspace, "worker-1", "topic-1", lead)
	if err != nil {
		t.Fatal("the worktree must be made once the repository's turn is free")
	}
	unlock, err = folders.LockWorktreeRepository(t.Context(), common)
	if err != nil {
		t.Fatal("take the repository's turn again")
	}
	removed := make(chan bool, 1)
	go func() { removed <- removeWorktree(nil, f.workspace, "worker-1", path) }()
	select {
	case <-removed:
		unlock()
		t.Fatal("a removal must wait for the repository's turn")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	if !<-removed {
		t.Fatal("the removal must finish once the repository's turn is free")
	}
}

// TestSprint9WorktreeEndsOfStarts checks that the runner removes a worker's worktree when a start
// ends, by a failure, by a stop or in the recovery, and says so in the report.
// Serial: it reopens a runner and recovers it, and recovery must confirm that its process groups
// exited; a sibling test's fork can hold the group's lease past the recovery wait.
func TestSprint9WorktreeEndsOfStarts(t *testing.T) {
	build := buildACPFixture(t)
	setup := func(t *testing.T) (*runnerFixture, string, string, string) {
		t.Helper()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal("resolve the workspace's parent")
		}
		workspace := filepath.Join(root, "workspace")
		f := newRunnerFixture(t, build, 3, func(opts *Options) { opts.Workspace = workspace })
		lead := f.repo(t, "lead")
		exclude := filepath.Join(lead, ".git", "info", "exclude")
		if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil || os.WriteFile(exclude, []byte("started\nstay\n"), 0o600) != nil {
			t.Fatal("ignore the scripted agent's markers")
		}
		f.git(t, lead, "commit", "--quiet", "--allow-empty", "-m", "The lead's commit.")
		return f, workspace, lead, f.git(t, lead, "rev-parse", "HEAD")
	}
	command := func(agent, start, lead, first, branch string) *linkv1.Command {
		cmd := runnerStartCommand(agent, start, lead, &first)
		cmd.GetStartAgent().WorktreeBranch = &branch
		return cmd
	}

	t.Run("a failed start removes the worktree it made", func(t *testing.T) {
		f, workspace, lead, first := setup(t)
		f.admit(t, command("worker-1", "start-1", lead, first, "lgtm/builder-1-aaaaaa"), nil).require(t, runnerFail)
		row := f.failedStart(t, "worker-1", "start-1", runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING)
		if !row.GetWorktreeRemoved() {
			t.Fatal("the failure must say that the worktree was removed")
		}
		requireFolder(t, filepath.Join(workspace, worktreesFolder, "worker-1"), false)
		if f.git(t, lead, "rev-parse", "refs/heads/lgtm/builder-1-aaaaaa") != first {
			t.Fatal("the branch must stay after the removal")
		}
	})

	t.Run("a stop removes a clean worktree and keeps a changed one", func(t *testing.T) {
		f, workspace, lead, first := setup(t)
		clean, changed := filepath.Join(workspace, worktreesFolder, "worker-1"), filepath.Join(workspace, worktreesFolder, "worker-2")
		for i, agent := range []string{"worker-1", "worker-2"} {
			start := "start-" + agent
			f.script(t, start, acpAutoScript().turn(runnerGoal).mark("started").
				reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
			branch := []string{"lgtm/builder-1-aaaaaa", "lgtm/builder-2-bbbbbb"}[i]
			f.admit(t, command(agent, start, lead, first, branch), nil).require(t, runnerDone)
		}
		f.marker(t, clean, "started")
		f.marker(t, changed, "started")
		f.git(t, clean, "commit", "--quiet", "--allow-empty", "-m", "The worker's commit.")
		commit := f.git(t, clean, "rev-parse", "HEAD")
		if os.WriteFile(filepath.Join(changed, "notes.txt"), []byte("draft"), 0o600) != nil {
			t.Fatal("leave an untracked file")
		}

		f.stop(t, "worker-1", "start-worker-1").require(t, runnerDone)
		if !f.ended(t, "worker-1", "start-worker-1", runnerRun, runnerStop).GetWorktreeRemoved() {
			t.Fatal("the end of a clean worktree's start must say that it was removed")
		}
		requireFolder(t, clean, false)
		if f.git(t, lead, "rev-parse", "refs/heads/lgtm/builder-1-aaaaaa") != commit {
			t.Fatal("the worker's commit must stay on its branch")
		}

		f.stop(t, "worker-2", "start-worker-2").require(t, runnerDone)
		if f.ended(t, "worker-2", "start-worker-2", runnerRun, runnerStop).GetWorktreeRemoved() {
			t.Fatal("a worktree with an untracked file must be reported as kept")
		}
		requireFolder(t, filepath.Join(changed, "notes.txt"), true)
		if f.git(t, lead, "symbolic-ref", "--short", "HEAD") != "main" {
			t.Fatal("the lead's checkout must keep its branch")
		}
	})

	t.Run("the recovery removes the worktree of a start that the restart ended", func(t *testing.T) {
		f, workspace, lead, first := setup(t)
		branch := "lgtm/builder-1-aaaaaa"
		request := &linkv1.StartAgent{AgentId: "worker-1", ResolvedPath: lead, FirstCommit: &first, WorktreeBranch: &branch,
			FolderTarget: attachedTarget(rootCommitForTest(t, lead))}
		checkout, reason := openWorktree(t.Context(), workspace, "worker-1", request)
		if checkout == nil {
			t.Fatalf("make the worktree, reason %d", reason)
		}
		_ = checkout.Dir.Close()
		// The earlier runner saved the start and died before its guard launched.
		if f.runner.saveJournal(guardJournal{AgentID: "worker-1", StartID: "start-1", RunID: runnerRun,
			Phase: guardPendingLaunch, CheckoutPath: checkout.Path}) != nil {
			t.Fatal("save the earlier runner's record")
		}
		f.reopen(t)
		row := f.waitReport(t, func(e *linkv1.Event) bool { return e.GetAgentEnded().GetStartId() == "start-1" }).GetAgentEnded()
		if row.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED || !row.GetWorktreeRemoved() {
			t.Fatal("the recovery must end the start with runner restarted and say that the worktree was removed")
		}
		requireFolder(t, checkout.Path, false)
	})
}
