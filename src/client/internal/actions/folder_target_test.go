package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// inWorktree names the fixture's folder as a worktree that the client made, which no mark proves.
func inWorktree() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
}

// TestRunUsesOnlyTheFolderThatItNames holds issue 1718 for an action run: a run without a folder
// target, or with a mark that the folder does not hold, ends errored with the client's sentence and
// makes no worktree from the folder.
func TestRunUsesOnlyTheFolderThatItNames(t *testing.T) {
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	other := strings.Repeat("0", 32)
	for name, c := range map[string]struct {
		target   *linkv1.FolderTarget
		sentence string
	}{
		"no target":    {nil, folders.ErrNoTarget.Error()},
		"another mark": {&linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &other}, folders.NotAttachedSentence},
	} {
		rec := newRecorder()
		r.Run(&linkv1.RunAction{FolderTarget: c.target, RunId: "31111111-2222-4333-8444-555555555555", CheckoutPath: repo,
			Commit: commit, File: ".github/workflows/check.yml"}, rec.emit)
		ended := rec.wait(t, 30*time.Second)
		if ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != c.sentence {
			t.Errorf("%s: the run ended %v, want errored with %q", name, ended, c.sentence)
		}
		if entries, _ := os.ReadDir(filepath.Join(workspace, worktreesFolder)); len(entries) != 0 {
			t.Errorf("%s: the refused run made a worktree", name)
		}
	}
}
