package link

import linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

// folderRefusalForServer adapts only the decoded wire copy. The durable report keeps its
// precise refusal so replay can negotiate again after a server upgrade or rollback.
func folderRefusalForServer(event *linkv1.Event, supportsMissing bool) {
	if supportsMissing {
		return
	}
	const missing = linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND
	const fallback = linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER
	if seen := event.GetFolderSeen(); seen.GetRefusal() == missing {
		seen.Result = &linkv1.FolderSeen_Refusal{Refusal: fallback}
	}
	if scanned := event.GetFolderScanned(); scanned.GetRefusal() == missing {
		scanned.Refusal = fallback
	}
	if listed := event.GetChildrenListed(); listed.GetRefusal() == missing {
		listed.Refusal = fallback
	}
}
