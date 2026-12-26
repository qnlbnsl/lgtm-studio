package folders

import (
	"context"
	"os"
	"path/filepath"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Inspect reports local checkout facts after establishing the working tree's status. It writes
// nothing into the folder: the server recognizes an attached folder by the reported path, first
// commit and remote (issue 2033).
func Inspect(ctx context.Context, path, home string) (*linkv1.FolderFacts, linkv1.FolderRefusal) {
	// The preflight for a first project inspects the resolved repository path.
	// Leave time for the link to send a specific refusal before its five-second deadline.
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	unlock, err := LockWorktreeRepository(wait, filepath.Join(path, ".git"))
	cancel()
	if err != nil {
		return nil, linkv1.FolderRefusal_FOLDER_REFUSAL_BUSY
	}
	defer unlock()
	checkout, facts, refusal := readCheckout(ctx, path, home)
	if refusal != folderOK {
		return nil, refusal
	}
	clean, err := workingTreeClean(ctx, checkout)
	if err != nil {
		return nil, folderNotReadable
	}
	facts.Clean = clean && (facts.CurrentCommit != nil || EmptyCheckout(checkout.root))
	return facts, folderOK
}

// EmptyCheckout also counts ignored files, empty directories and links.
func EmptyCheckout(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 1 && entries[0].Name() == ".git" && entries[0].IsDir()
}
