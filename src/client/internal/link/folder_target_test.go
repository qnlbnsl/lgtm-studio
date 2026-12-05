package link

import (
	"context"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// attachForTest attaches the checkout at path as an Add does, and names it by the mark that the
// attachment wrote (issue 1718).
func attachForTest(t *testing.T, path string) *linkv1.FolderTarget {
	t.Helper()
	facts, refusal := folders.Inspect(t.Context(), path, "", folders.Look{Attach: true})
	mark := facts.GetAttachmentMark()
	if !folders.ValidAttachmentMark(mark) {
		t.Fatalf("the attachment of the checkout wrote no mark (refusal %s)", refusal)
	}
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, AttachmentMark: &mark}
}

// stagedGitFolder stands for the initialization of a staged repository: it makes the Git folder
// that the attachment mark is written into, because a creation without a mark fails (issue 1718).
func stagedGitFolder(_ context.Context, stage *os.File) error {
	return unix.Mkdirat(int(stage.Fd()), ".git", 0o700)
}
