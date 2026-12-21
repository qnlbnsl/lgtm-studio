package teams

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestMergeRefusalPhrasesOfTheRuleOfIdentity: the notice of a refused merge says which fault of the
// rule of identity the main checkout has (issue 2033).
func TestMergeRefusalPhrasesOfTheRuleOfIdentity(t *testing.T) {
	t.Parallel()
	for reason, want := range map[webv1.MergeRefusalReason]string{
		webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_MISSING:       "the main checkout is absent",
		webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_A_GIT_REPOSITORY: "the main checkout is not a Git repository",
		webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_OTHER_REPOSITORY:     "the main checkout holds another repository",
	} {
		if got := mergeRefusalPhrase(reason); got != want {
			t.Errorf("%s: the phrase is %q, want %q.", reason, got, want)
		}
	}
}
