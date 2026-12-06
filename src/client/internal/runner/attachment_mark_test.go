package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// These tests hold issue 1718 at the start: a start runs only in the folder that its target names,
// a refusal reaches the server as a start failure with one sentence, and a folder that the server
// holds without a mark is refused as a folder with another mark is. A lead in its own worktree
// starts a worker on a new branch from that worktree.

func TestStartInAFolderWithoutItsAttachmentMarkFails(t *testing.T) {
	f := newRunnerFixture(t, buildACPFixture(t), 1)
	dir := f.repo(t, "lead")
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().FolderTarget = attachedTarget(strings.Repeat("0", 32))
	f.admit(t, command, nil).require(t, runnerFail)
	failed := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if failed.GetErrorMessage() != folders.NotAttachedSentence {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.NotAttachedSentence)
	}
	f.requireSafeRelease(t)
}

func TestStartWithoutAFolderTargetFails(t *testing.T) {
	f := newRunnerFixture(t, buildACPFixture(t), 1)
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

// The owner decided on 2026-12-05 that no folder takes a mark after it was attached (issue 1982):
// a start whose target names a folder held without a mark fails as a changed folder, with the
// sentence of another mark, and writes no mark.
func TestStartInAFolderHeldWithoutAMarkFails(t *testing.T) {
	f := newRunnerFixture(t, buildACPFixture(t), 1)
	dir := f.repo(t, "lead")
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
		FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"}
	f.admit(t, command, nil).require(t, runnerFail)
	failed := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if failed.GetErrorMessage() != folders.NotAttachedSentence {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.NotAttachedSentence)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git", folders.AttachmentMarkName)); !os.IsNotExist(err) {
		t.Errorf("the refused start wrote a mark (error %v)", err)
	}
	f.requireSafeRelease(t)
}

func TestWorktreeStartChecksTheMarkOfTheLeadsCheckoutFirst(t *testing.T) {
	f := newWorktreeFixture(t)

	request := f.request("feature/marked")
	for name, target := range map[string]*linkv1.FolderTarget{
		"another mark": attachedTarget(strings.Repeat("f", 32)),
		// The lead's checkout is not a worktree that the client made.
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

	request.FolderTarget = attachedTarget(f.mark)
	checkout, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request)
	if checkout == nil {
		t.Fatalf("the start with the lead's own mark was refused with %s and %v", reason, err)
	}
	_ = checkout.Dir.Close()
}
