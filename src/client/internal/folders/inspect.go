package folders

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Look says what an inspection does with the attachment mark (issue 1718).
type Look struct {
	// Attach is an Add of a folder that the server does not hold: the inspection writes a mark
	// when the folder has none. A folder whose entry holds no mark reports no mark.
	Attach bool
	// Attached is the attached folder that the server holds at the path (LookAtFolder.attached).
	// The folder must pass its check, and the inspection writes no mark.
	Attached *linkv1.FolderTarget
	// Lookup names the attached folder that the server holds at the resolved root of the
	// checkout, when Attached is nil (issue 1977). A found folder is compared as Attached is, and
	// an Add writes no mark into it. An error refuses the inspection as not readable, so no mark is
	// written without the question answered.
	Lookup func(ctx context.Context, root string) (*linkv1.FolderTarget, error)
}

// Inspect reports local checkout facts after establishing the working tree's status, with the
// checkout's attachment mark as look asks (issue 1718). Without Attach or Attached it only reads a
// mark that the folder holds.
func Inspect(ctx context.Context, path, home string, look Look) (*linkv1.FolderFacts, linkv1.FolderRefusal) {
	checkout, facts, refusal := readCheckout(ctx, path, home)
	if refusal != folderOK {
		return nil, refusal
	}
	clean, err := workingTreeClean(ctx, checkout)
	if err != nil {
		return nil, folderNotReadable
	}
	facts.Clean = clean
	if look.Attached == nil && look.Lookup != nil {
		saved, err := look.Lookup(ctx, checkout.root)
		if err != nil {
			return nil, folderNotReadable
		}
		if saved != nil {
			look.Attached, look.Attach = saved, false
		}
	}
	switch {
	case look.Attached != nil:
		if look.Attached.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED {
			return nil, folderPathNotUsable
		}
		facts.AttachmentMark = look.Attached.AttachmentMark
		err := checkMark(ctx, checkout, look.Attached)
		switch {
		case errors.Is(err, ErrGitFolderTrackable):
			return nil, linkv1.FolderRefusal_FOLDER_REFUSAL_GIT_FOLDER_TRACKABLE
		case err != nil:
			return nil, linkv1.FolderRefusal_FOLDER_REFUSAL_FOLDER_CHANGED
		}
	case gitFolderTrackable(checkout.root, checkout.gitDir):
		if look.Attach {
			return nil, linkv1.FolderRefusal_FOLDER_REFUSAL_GIT_FOLDER_TRACKABLE
		}
	case look.Attach:
		if mark, err := ensureAttachmentMark(ctx, checkout.gitDir); err == nil && mark != "" {
			facts.AttachmentMark = &mark
		}
	default:
		if mark, err := readAttachmentMark(ctx, checkout.gitDir); err == nil && mark != "" {
			facts.AttachmentMark = &mark
		}
	}
	return facts, folderOK
}
