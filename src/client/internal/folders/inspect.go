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
	// The folder must pass its check, and the inspection writes a mark only to adopt one.
	Attached *linkv1.FolderTarget
	// Adopt offers a mark for an attached folder that the server holds without one. The
	// inspection reports the mark only after the server accepted it.
	Adopt Adopt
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
	switch {
	case look.Attached != nil:
		kind := look.Attached.GetKind()
		if kind != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED &&
			kind != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK {
			return nil, folderPathNotUsable
		}
		facts.AttachmentMark = look.Attached.AttachmentMark
		err := checkMark(ctx, checkout.root, checkout, look.Attached, func(ctx context.Context, folderID, path, mark string) error {
			if look.Adopt == nil {
				return ErrNotAttached
			}
			if err := look.Adopt(ctx, folderID, path, mark); err != nil {
				return err
			}
			facts.AttachmentMark = &mark
			return nil
		})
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
