package folders

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Inspect reports local checkout facts after establishing the working tree's status. It writes
// nothing into the folder: the server recognizes an attached folder by the reported path, first
// commit and remote (issue 2033).
func Inspect(ctx context.Context, path, home string) (*linkv1.FolderFacts, linkv1.FolderRefusal) {
	checkout, facts, refusal := readCheckout(ctx, path, home)
	if refusal != folderOK {
		return nil, refusal
	}
	clean, err := workingTreeClean(ctx, checkout)
	if err != nil {
		println("inspection diagnostic inspect 19")
		return nil, folderNotReadable
	}
	facts.Clean = clean
	return facts, folderOK
}
