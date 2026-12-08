package link

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"testing"
)

func TestPickerMissingPathSurvivesReplay(t *testing.T) {
	seen := &linkv1.FolderSeen{OperationId: sprint5ID(1), CommandId: sprint5ID(2), Result: &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND}}
	if !validFolderReport(seen) {
		t.Fatal("A missing path must remain a valid refusal during replay.")
	}
}
