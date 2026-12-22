package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestHarnessChoiceCarriesAdapterRefusal(t *testing.T) {
	t.Parallel()
	const cause = "The guard could not verify or execute the adapter."
	report := &linkv1.HarnessDescribed{
		Result: &linkv1.HarnessDescribed_Failure{
			Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING,
		},
		AdapterRefusal: cause,
	}
	choice := harnessChoiceResult("claude", report)
	if choice.GetFailure() != webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING ||
		choice.GetAdapterRefusal() != cause {
		t.Fatalf("The website's harness choice was %v.", choice)
	}
}
