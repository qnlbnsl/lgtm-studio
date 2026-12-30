package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// These tests hold issues 1718 and 2033 at the start: a start runs only in the folder that its
// target names, and a refusal reaches the server as a start failure with one sentence that says
// whether the folder is gone, is not a Git repository or holds another repository. A lead in its
// own worktree starts a worker on a new branch from that worktree.

func refusalFixture(t *testing.T) *runnerFixture {
	t.Helper()
	return newRunnerFixture(t, acpFixtureBuild{}, 1, func(o *Options) {
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
			t.Error("A refused start reached the adapter.")
			return adapterLaunch{}, errGuardAdapter
		}
	})
}

func TestStartInAFolderOfAnotherRepositoryFails(t *testing.T) {
	t.Parallel()
	f := refusalFixture(t)
	dir := f.repo(t, "lead")
	// The folder has a commit, because a folder without one is accepted for any saved roots.
	f.git(t, dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit", "--quiet", "--allow-empty", "-m", "first")
	other := strings.Repeat("0", 40)
	command := runnerStartCommand(runnerAgent, runnerStart, dir, &other)
	command.GetStartAgent().FolderTarget = attachedTarget(&other)
	f.admit(t, command, nil).require(t, runnerFail)
	failed := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if failed.GetErrorMessage() != folders.OtherRepositorySentence {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.OtherRepositorySentence)
	}
	f.requireSafeRelease(t)
}

func TestStartInAGoneFolderFails(t *testing.T) {
	t.Parallel()
	f := refusalFixture(t)
	dir := f.repo(t, "lead")
	first := rootCommitForTest(t, dir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	command := runnerStartCommand(runnerAgent, runnerStart, dir, first)
	command.GetStartAgent().FolderTarget = attachedTarget(first)
	f.admit(t, command, nil).require(t, runnerFail)
	failed := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING)
	if failed.GetErrorMessage() != folders.FolderGoneSentence {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.FolderGoneSentence)
	}
	f.requireSafeRelease(t)
}

func TestStartWithoutAFolderTargetFails(t *testing.T) {
	t.Parallel()
	f := refusalFixture(t)
	dir := f.repo(t, "lead")
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().FolderTarget = &linkv1.FolderTarget{}
	f.admit(t, command, nil).require(t, runnerFail)
	failed := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if failed.GetErrorMessage() != folders.ErrNoTarget.Error() {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.ErrNoTarget.Error())
	}
	f.requireSafeRelease(t)
}

func TestWorktreeStartChecksTheLeadsCheckoutFirst(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)

	request := f.request("feature/checked")
	other := strings.Repeat("0", 40)
	request.FirstCommit, request.FolderTarget = &other, attachedTarget(&other)
	if checkout, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request); checkout != nil ||
		reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || !errors.Is(err, folders.ErrOtherRepository) {
		if checkout != nil {
			_ = checkout.Dir.Close()
		}
		t.Errorf("another repository gave %s with %v, want FOLDER_CHANGED with %q", reason, err, folders.OtherRepositorySentence)
	}
	request.FirstCommit = &f.first
	for name, target := range map[string]*linkv1.FolderTarget{
		// The lead's checkout is not a worktree that the runner made.
		"a worktree target": {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
		"a workspace":       {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE},
		"no target":         nil,
	} {
		request.FolderTarget = target
		checkout, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request)
		if checkout != nil {
			_ = checkout.Dir.Close()
			t.Fatalf("%s: a worktree was made from the lead's checkout", name)
		}
		if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || err == nil {
			t.Errorf("%s: the refusal was %s with %v, want FOLDER_CHANGED with a sentence", name, reason, err)
		}
		if _, err := os.Stat(filepath.Join(f.workspace, worktreesFolder, "worker-1")); !os.IsNotExist(err) {
			t.Errorf("%s: the refused start made its worktree", name)
		}
	}

	request.FolderTarget = attachedTarget(&f.first)
	checkout, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request)
	if checkout == nil {
		t.Fatalf("the start from the lead's checkout was refused with %s and %v", reason, err)
	}
	_ = checkout.Dir.Close()
}
