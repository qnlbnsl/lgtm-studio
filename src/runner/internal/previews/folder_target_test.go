package previews

import (
	"os/exec"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// inWorktree names the fixture's folder as a worktree that the runner made.
func inWorktree() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
}

// TestPreviewRunsOnlyInTheFolderThatItNames holds issues 1718 and 2033 for a preview: a preview
// without a folder target, or whose attached folder holds another repository, fails with the
// runner's sentence and never starts its command.
func TestPreviewRunsOnlyInTheFolderThatItNames(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	checkout := t.TempDir()
	// The checkout has a commit, because a folder without one is accepted for any saved roots
	// (issue 2033).
	for _, args := range [][]string{{"init", "--quiet", checkout},
		{"-C", checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "first"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Env = testgit.Env()
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("could not make the checkout: %v. %s", err, output)
		}
	}
	other := strings.Repeat("0", 40)
	for name, c := range map[string]struct {
		target   *linkv1.FolderTarget
		sentence string
	}{
		"no target":          {nil, folders.ErrNoTarget.Error()},
		"another repository": {&linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, RootCommits: []string{other}}, folders.OtherRepositorySentence},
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
		if _, ok := runner.endpoint(previewOne); ok {
			t.Errorf("%s: the refused preview takes requests", name)
		}
	}
}

// TestPreviewRunsOnlyWithTheSourceCommit holds issue 2661. An application whose checkout lacks the
// commit that an import covers would show other code than the evidence names.
func TestPreviewRunsOnlyWithTheSourceCommit(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	checkout := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
		cmd.Env = testgit.Env()
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v. %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "--quiet", "--initial-branch=main")
	git("commit", "--quiet", "--allow-empty", "-m", "start")
	git("checkout", "--quiet", "-b", "upstream")
	git("commit", "--quiet", "--allow-empty", "-m", "refreshed")
	refreshed := git("rev-parse", "HEAD")
	git("checkout", "--quiet", "main")
	got := newReports()
	request := &linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: checkout,
		Command: "sleep 300", Port: freePort(t), SourceCommit: refreshed}
	if outcome := runner.Run(request, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatal("started an application without the source commit", outcome)
	}
	failed := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	if last := failed[len(failed)-1]; !strings.Contains(last.GetError(), refreshed) {
		t.Fatal("the failure does not name the commit", last)
	}
	// The team's own commits may follow the source commit.
	git("merge", "--quiet", "upstream")
	git("commit", "--quiet", "--allow-empty", "-m", "drawing")
	if outcome := runner.Run(request, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("refused a checkout with the source commit", outcome)
	}
}
