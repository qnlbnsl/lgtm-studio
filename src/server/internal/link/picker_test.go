package link

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"testing"
)

func TestPickerMissingPathReports(t *testing.T) {
	refusal := linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND
	seen := &linkv1.FolderSeen{OperationId: firstRunOperation, CommandId: firstRunCommand, Result: &linkv1.FolderSeen_Refusal{Refusal: refusal}}
	if !validFolderSeen(seen) {
		t.Fatal("A missing path must reach the folder operation.")
	}
	if !validFolderPage(firstRunOperation, firstRunCommand, 0, 1, "", refusal, 0, false) {
		t.Fatal("A missing path must reach scanning and listing.")
	}
	if validFolderPage(firstRunOperation, firstRunCommand, 0, 1, "/folder", refusal, 1, false) {
		t.Fatal("A refusal must not carry folder contents.")
	}
}
