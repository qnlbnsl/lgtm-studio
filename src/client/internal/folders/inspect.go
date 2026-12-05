package folders

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Inspect reports local checkout facts after establishing the working tree's status. It reports
// the checkout's attachment mark and writes one first when the checkout has none (issue 1718).
// A mark that cannot be read or written leaves FolderFacts.attachment_mark absent.
func Inspect(ctx context.Context, path, home string) (*linkv1.FolderFacts, linkv1.FolderRefusal) {
	checkout, facts, refusal := readCheckout(ctx, path, home)
	if refusal != folderOK {
		return nil, refusal
	}
	clean, err := workingTreeClean(ctx, checkout)
	if err != nil {
		return nil, folderNotReadable
	}
	facts.Clean = clean
	if mark, err := ensureAttachmentMark(ctx, checkout.gitDir); err == nil && mark != "" {
		facts.AttachmentMark = &mark
	}
	return facts, folderOK
}
