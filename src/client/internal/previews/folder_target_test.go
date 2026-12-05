package previews

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// inWorktree names the fixture's folder as a worktree that the client made, which no mark proves.
func inWorktree() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
}

// TestPreviewRunsOnlyInTheFolderThatItNames holds issue 1718 for a preview: a preview without a
// folder target, or with a mark that the folder does not hold, fails with the client's sentence and
// never starts its command.
func TestPreviewRunsOnlyInTheFolderThatItNames(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	checkout := t.TempDir()
	if output, err := exec.CommandContext(t.Context(), "git", "init", "--quiet", checkout).CombinedOutput(); err != nil {
		t.Fatalf("could not make the checkout: %v. %s", err, output)
	}
	other := strings.Repeat("0", 32)
	for name, c := range map[string]struct {
		target   *linkv1.FolderTarget
		sentence string
	}{
		"no target":    {nil, folders.ErrNoTarget.Error()},
		"another mark": {&linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &other}, folders.NotAttachedSentence},
	} {
		got := newReports()
		outcome := runner.Run(&linkv1.RunPreview{FolderTarget: c.target, PreviewId: previewOne, CheckoutPath: checkout,
			Command: "sleep 300", Port: freePort(t)}, got.emit)
		if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
			t.Errorf("%s: the outcome was %v, want failed", name, outcome)
		}
		failed := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
		if last := failed[len(failed)-1]; last.GetError() != c.sentence {
			t.Errorf("%s: the preview failed with %q, want %q", name, last.GetError(), c.sentence)
		}
		if _, ok := runner.port(previewOne); ok {
			t.Errorf("%s: the refused preview takes requests", name)
		}
	}
}
