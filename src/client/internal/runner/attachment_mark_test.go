package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
)

// These tests hold issue 1718 at the start: a start that names an attachment mark runs only in a
// folder with that mark, and a refusal reaches the server as a start failure with one sentence.

func TestStartInAFolderWithoutItsAttachmentMarkFails(t *testing.T) {
	f := newRunnerFixture(t, buildACPFixture(t), 1)
	dir := f.repo(t, "lead")
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().AttachmentMark = proto.String(strings.Repeat("0", 32))
	f.admit(t, command, nil).require(t, runnerFail)
	failed := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if failed.GetErrorMessage() != folders.NotAttachedSentence {
		t.Errorf("the start failed with the message %q, want %q", failed.GetErrorMessage(), folders.NotAttachedSentence)
	}
	f.requireSafeRelease(t)
}

// markLead writes the lead's attachment mark as an attachment does and returns it.
func (f worktreeFixture) markLead(t *testing.T) string {
	t.Helper()
	facts, refusal := folders.Inspect(t.Context(), f.lead, "")
	if facts.GetAttachmentMark() == "" {
		t.Fatalf("the inspection of the lead's checkout wrote no mark (refusal %s)", refusal)
	}
	return facts.GetAttachmentMark()
}

func TestWorktreeStartChecksTheMarkOfTheLeadsCheckoutFirst(t *testing.T) {
	f := newWorktreeFixture(t)
	mark := f.markLead(t)

	request := f.request("feature/marked")
	request.AttachmentMark = proto.String(strings.Repeat("f", 32))
	checkout, reason, message := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request)
	if checkout != nil {
		_ = checkout.Dir.Close()
		t.Fatal("a worktree was made from a lead's checkout with another mark")
	}
	if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || message != folders.NotAttachedSentence {
		t.Errorf("the refusal was %s with %q, want FOLDER_CHANGED with %q", reason, message, folders.NotAttachedSentence)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, worktreesFolder, "worker-1")); !os.IsNotExist(err) {
		t.Error("the refused start made its worktree")
	}

	request.AttachmentMark = proto.String(mark)
	checkout, reason, message = openAttachedWorktree(t.Context(), f.workspace, "worker-1", request)
	if checkout == nil {
		t.Fatalf("the start with the lead's own mark was refused with %s and %q", reason, message)
	}
	_ = checkout.Dir.Close()
}
