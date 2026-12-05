package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// These tests hold issue 1718 at the start: a start runs only in the folder that its target names,
// a refusal reaches the server as a start failure with one sentence, and a mark adopted for a
// folder that the server holds without one is accepted by the server before the start uses the
// folder. A lead in its own worktree starts a worker on a new branch from that worktree.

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

func TestStartInAFolderHeldWithoutAMarkUsesItOnlyAfterTheServerAccepted(t *testing.T) {
	const folderID = "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"
	unmarked := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK, FolderId: folderID}

	// The server refuses the offered mark: the start fails as a changed folder.
	refused := newRunnerFixture(t, buildACPFixture(t), 1, func(o *Options) {
		o.Adopt = func(context.Context, string, string, string) error { return errors.New("the row holds another mark") }
	})
	dir := refused.repo(t, "lead")
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().FolderTarget = unmarked
	refused.admit(t, command, nil).require(t, runnerFail)
	failed := refused.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if failed.GetErrorMessage() != folders.NotAttachedSentence {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.NotAttachedSentence)
	}
	refused.requireSafeRelease(t)

	// The server accepts it: the offer names the row and the folder, before the start.
	var offered []string
	var reportsAtOffer int
	var f *runnerFixture
	f = newRunnerFixture(t, buildACPFixture(t), 1, func(o *Options) {
		o.Adopt = func(_ context.Context, id, path, mark string) error {
			offered = append(offered, id, path, mark)
			reportsAtOffer = len(f.reports.snapshot())
			return nil
		}
	})
	dir = f.repo(t, "lead")
	command = runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().FolderTarget = unmarked
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}), false)
	f.admit(t, command, nil).require(t, runnerDone)
	if len(offered) != 3 || offered[0] != folderID || offered[1] != dir || !folders.ValidAttachmentMark(offered[2]) {
		t.Fatalf("the offer was %q, want the row %q, the folder %q and a mark", offered, folderID, dir)
	}
	for _, e := range f.reports.snapshot()[:reportsAtOffer] {
		if e.GetAgentStarted() != nil {
			t.Fatal("the start was reported before the server accepted the mark")
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, ".git", "lgtm-attachment"))
	if err != nil || strings.TrimSpace(string(data)) != offered[2] {
		t.Errorf("the folder holds %q, and the offer named %q (error %v)", data, offered[2], err)
	}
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
