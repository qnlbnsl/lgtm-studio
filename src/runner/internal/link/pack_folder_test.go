package link

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
)

// TestPackOfAFailedFolderSaysWhichFault holds issue 2033: a test source is never packed from an
// attached folder that is gone, is not a Git repository or holds another repository, and the
// fault says which of the three it is.
func TestPackOfAFailedFolderSaysWhichFault(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Owner", "-c", "user.email=owner@example.test"}, args...)...)
		cmd.Dir = dir
		cmd.Env = testgit.Env()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	repository := func(name, message string) (string, string) {
		t.Helper()
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		git(dir, "init", "--quiet", "-b", "main")
		git(dir, "commit", "--quiet", "--allow-empty", "-m", message)
		return dir, git(dir, "rev-parse", "HEAD")
	}
	dir, first := repository("attached", "first")
	t.Run("comparison and project commits", func(t *testing.T) {
		git(dir, "checkout", "-q", "-b", "work")
		git(dir, "commit", "-q", "--allow-empty", "-m", "next")
		head := git(dir, "rev-parse", "HEAD")
		pack := &linkv1.PackTestSource{RunId: testActionRunID, ResolvedPath: dir, FirstCommit: &first, Branch: "work", FolderTarget: attachedForTest(&first), MergeTarget: "main"}
		report := packCheckout(t.Context(), pack, heldSource{}, "")
		if !validTestSourcePacked(report) || report.GetSource().GetCommit() != head || report.GetSource().GetBaseCommit() != first {
			t.Fatal(report)
		}
		pack.MergeTarget, pack.Commit = "", first
		report = packCheckout(t.Context(), pack, heldSource{}, "")
		if !validTestSourcePacked(report) || report.GetSource().GetCommit() != first || report.GetSource().GetBaseCommit() != "" {
			t.Fatal(report)
		}
	})
	other, _ := repository("other", "another history")
	plain := filepath.Join(base, "plain")
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		path string
		want linkv1.TestJobFault
	}{
		"a gone folder":      {filepath.Join(base, "gone"), linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_GONE},
		"a plain folder":     {plain, linkv1.TestJobFault_TEST_JOB_FAULT_NOT_A_GIT_REPOSITORY},
		"another repository": {other, linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY},
	} {
		packed := packCheckout(t.Context(), &linkv1.PackTestSource{RunId: testActionRunID, ResolvedPath: tc.path, FirstCommit: &first,
			FolderTarget: attachedForTest(&first)}, nil, "")
		if packed.GetFault() != tc.want || !validTestSourcePacked(packed) {
			t.Errorf("%s: the pack reported %v, want %s", name, packed.GetResult(), tc.want)
		}
	}
}

// TestFileLabelsRefusalKeepsItsSentence holds review m1 of issue 1718: a file-label command that
// its folder refuses fails, and the runner's log keeps the refusal's sentence.
func TestFileLabelsRefusalKeepsItsSentence(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	h := newCommandHandler(nil, nil, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
	h.runner.labels = refusingLabels{folders.ErrOtherRepository}
	if outcome := h.fileLabelsOutcome(t.Context(), &linkv1.FileLabels{}); outcome != outcomeFailed {
		t.Fatalf("the refused command ended %v, want failed", outcome)
	}
	if !strings.Contains(logs.String(), folders.OtherRepositorySentence) {
		t.Fatalf("the log does not keep the sentence of the refused folder:\n%s", logs.String())
	}
}

type refusingLabels struct{ err error }

func (r refusingLabels) ApplyCommand(context.Context, *linkv1.FileLabels) error { return r.err }

type heldSource struct{ testsource.Sender }

func (heldSource) HasTestSource(context.Context, *linkv1.HasTestSourceRequest) (*linkv1.HasTestSourceResponse, error) {
	return &linkv1.HasTestSourceResponse{Held: true}, nil
}
