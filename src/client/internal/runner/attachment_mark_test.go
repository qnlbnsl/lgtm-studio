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
// a refusal reaches the server as a start failure with one sentence, and a mark adopted for a
// folder that the server holds without one is reported before the start uses the folder.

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

func TestStartInAFolderHeldWithoutAMarkReportsTheAdoptionFirst(t *testing.T) {
	f := newRunnerFixture(t, buildACPFixture(t), 1)
	dir := f.repo(t, "lead")
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK}
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}), false)
	f.admit(t, command, nil).require(t, runnerDone)

	adopted, started := -1, -1
	var mark string
	for i, e := range f.reports.snapshot() {
		if a := e.GetAttachmentMarkAdopted(); a != nil && adopted < 0 {
			adopted, mark = i, a.GetAttachmentMark()
			if a.GetResolvedPath() != dir {
				t.Errorf("the adoption names %q, want %q", a.GetResolvedPath(), dir)
			}
		}
		if e.GetAgentStarted() != nil && started < 0 {
			started = i
		}
	}
	if adopted < 0 || started >= 0 && started < adopted {
		t.Fatalf("the adoption is report %d and the start report %d, want the adoption first", adopted, started)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".git", "lgtm-attachment"))
	if err != nil || strings.TrimSpace(string(data)) != mark || !folders.ValidAttachmentMark(mark) {
		t.Errorf("the folder holds %q, and the adoption reported %q (error %v)", data, mark, err)
	}
}

func TestWorktreeStartChecksTheMarkOfTheLeadsCheckoutFirst(t *testing.T) {
	f := newWorktreeFixture(t)

	request := f.request("feature/marked")
	for name, target := range map[string]*linkv1.FolderTarget{
		"another mark":      attachedTarget(strings.Repeat("f", 32)),
		"a worktree target": {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
		"no target":         nil,
	} {
		request.FolderTarget = target
		checkout, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request, nil)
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
	checkout, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request, nil)
	if checkout == nil {
		t.Fatalf("the start with the lead's own mark was refused with %s and %v", reason, err)
	}
	_ = checkout.Dir.Close()
}
