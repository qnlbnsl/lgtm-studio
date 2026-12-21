package projects_test

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
)

// TestTheSyncSentenceNamesTheFaultOfTheFolder: the local sync after a hosted merge says which fault
// of the rule of identity refused the main checkout (issue 2033).
func TestTheSyncSentenceNamesTheFaultOfTheFolder(t *testing.T) {
	t.Parallel()
	const opening = "GitHub merged the pull request. The local base checkout was not updated. "
	for reason, want := range map[webv1.MergeRefusalReason]string{
		webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_MISSING:       opening + foldertarget.FolderGoneSentence,
		webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_A_GIT_REPOSITORY: opening + foldertarget.NotGitRepositorySentence,
		webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_OTHER_REPOSITORY:     opening + foldertarget.OtherRepositorySentence,
	} {
		if got := projects.SyncSentenceForTest(nil, reason, "abc"); got != want {
			t.Errorf("%s: the sync says %q, want %q.", reason, got, want)
		}
	}
}
