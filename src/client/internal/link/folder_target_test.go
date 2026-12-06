package link

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// attachedForTest names the attached folder at a checkout by the root commit that the server
// stored for it, or by none for nil (issue 2033).
func attachedForTest(first *string) *linkv1.FolderTarget {
	target := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED}
	if first != nil {
		target.RootCommits = []string{*first}
	}
	return target
}

// requireNoAttachmentFile checks that nothing wrote the file of the removed attachment mark into
// the Git folder gitDir (issue 2033).
func requireNoAttachmentFile(t *testing.T, gitDir string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(gitDir, "lgtm-attachment")); !os.IsNotExist(err) {
		t.Errorf("the Git folder holds the file of an attachment mark (error %v)", err)
	}
}
