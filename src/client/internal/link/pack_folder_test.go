package link

import (
	"bytes"
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestPackOfAChangedFolderKeepsItsReason holds review m1 of issue 1718: a test source is never
// packed from a folder that fails its target, and the fault names the changed folder, also when
// the stored mark differs or the server holds the folder without a mark.
func TestPackOfAChangedFolderKeepsItsReason(t *testing.T) {
	checkout, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"},
		{"-c", "user.name=Owner", "-c", "user.email=owner@example.test", "commit", "--allow-empty", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = checkout
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Git %v failed: %v\n%s", args, err, out)
		}
	}
	attachForTest(t, checkout)
	other := strings.Repeat("0", 32)
	for name, target := range map[string]*linkv1.FolderTarget{
		"another mark": {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &other},
		"held without a mark": {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
			FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"},
	} {
		packed := packCheckout(t.Context(), &linkv1.PackTestSource{RunId: "run", ResolvedPath: checkout, FolderTarget: target}, nil, "")
		if packed.GetFault() != linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_CHANGED {
			t.Errorf("%s: the pack reported %v, want the fault of a changed folder", name, packed.GetResult())
		}
	}
}

// TestFileLabelsRefusalKeepsItsSentence holds review m1 of issue 1718: a file-label command that
// its folder refuses fails, and the client's log keeps the refusal's sentence.
func TestFileLabelsRefusalKeepsItsSentence(t *testing.T) {
	var logs bytes.Buffer
	h := newCommandHandler(nil, nil, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
	h.runner.labels = refusingLabels{folders.ErrNotAttached}
	if outcome := h.fileLabelsOutcome(t.Context(), &linkv1.FileLabels{}); outcome != outcomeFailed {
		t.Fatalf("the refused command ended %v, want failed", outcome)
	}
	if !strings.Contains(logs.String(), folders.NotAttachedSentence) {
		t.Fatalf("the log does not keep the sentence of a changed folder:\n%s", logs.String())
	}
}

type refusingLabels struct{ err error }

func (r refusingLabels) ApplyCommand(context.Context, *linkv1.FileLabels) error { return r.err }

// TestALookAsksForTheSavedFolderOnlyWithoutATarget holds issue 1977 and review M1: a look or an
// Add whose command names no saved folder asks the server for the folder at the root that it
// resolves, and a command that names one is compared with that folder only.
func TestALookAsksForTheSavedFolderOnlyWithoutATarget(t *testing.T) {
	original := inspectFolder
	t.Cleanup(func() { inspectFolder = original })
	looks := make(chan folders.Look, 1)
	inspectFolder = func(_ context.Context, _, _ string, look folders.Look) (*linkv1.FolderFacts, linkv1.FolderRefusal) {
		looks <- look
		return &linkv1.FolderFacts{}, linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED
	}
	mark := strings.Repeat("a", 32)
	saved := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &mark}
	var asked []string
	h := newCommandHandler(nil, nil, nil, nil, nil)
	h.findAttached = func(_ context.Context, path string) (*linkv1.FolderTarget, error) {
		asked = append(asked, path)
		return saved, nil
	}
	base := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	clock := serverClock{serverTime: base, proofOK: true, elapsed: func() (time.Duration, error) { return time.Second, nil }}
	for _, tc := range []struct {
		name   string
		action *linkv1.LookAtFolder
		asks   bool
	}{
		{"an Add without a target", &linkv1.LookAtFolder{Path: "/work/repo/sub", OperationId: "add", SaveCheckout: true}, true},
		{"a look without a target", &linkv1.LookAtFolder{Path: "/work/repo/sub", OperationId: "look"}, true},
		{"an Add with a target", &linkv1.LookAtFolder{Path: "/work/repo", OperationId: "held", SaveCheckout: true, Attached: saved}, false},
	} {
		h.startFolder(t.Context(), commandAttempt{id: tc.name}, tc.action, clock, base, base.Add(time.Minute))
		look := <-looks
		<-h.folderCompleted
		h.folder.cancel()
		if look.Lookup != nil != tc.asks {
			t.Errorf("%s: the look asks the server %v, want %v", tc.name, look.Lookup != nil, tc.asks)
		}
		if look.Lookup != nil {
			if target, err := look.Lookup(t.Context(), "/work/repo"); err != nil || target != saved || asked[len(asked)-1] != "/work/repo" {
				t.Errorf("%s: the look's question gave %v, %v", tc.name, target, err)
			}
		}
	}
}
