package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCodexHarnessReports(t *testing.T) {
	t.Parallel()
	for harness, want := range map[string]bool{"claude": true, "codex": true, "cursor": true, "unknown-harness": false} {
		described := &linkv1.HarnessDescribed{
			CommandId: "018f0bab-b00f-7a1c-8abc-000000000011", Harness: harness,
			Result: &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
		}
		if validHarnessDescribed(described) != want || describedHarness(harness) != want {
			t.Fatalf("the link's acceptance of a description of %s is not %v", harness, want)
		}
	}
}
