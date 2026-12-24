package projects

import (
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestPickerMissingPathMapping(t *testing.T) {
	t.Parallel()
	refusal := linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND
	if got := folderScanRefusal(refusal); got != webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_NOT_FOUND {
		t.Errorf("scan refusal = %v", got)
	}
	key := folderReportFailure(refusal)
	if key != "not_found" {
		t.Fatalf("stored reason = %q", key)
	}
	err := storedFolderFailure(key)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || err.Error() != "failed_precondition: Nothing exists at this path." {
		t.Fatalf("public failure = %v", err)
	}
}
