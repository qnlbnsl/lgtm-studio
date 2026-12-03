package agents

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestHarnessWithNoEffortsRequiresItsAutomaticReviewMode(t *testing.T) {
	for _, harness := range []struct {
		name, mode, other string
	}{
		{"gemini", "autoEdit", "plan"},
		{"cursor", "agent", "ask"},
	} {
		t.Run(harness.name, func(t *testing.T) {
			description := &webv1.HarnessDescription{
				AdapterVersion: "fixture", SignedIn: true,
				Modes:  []*webv1.HarnessOption{{Id: harness.mode}},
				Models: []*webv1.HarnessModel{{Id: "fixture-model"}},
			}
			if !leadHarness(harness.name) || !supportsLeadSelection(harness.name, description, "fixture-model", "") {
				t.Fatal("An installed harness offering its Automatic review mode and selected model was refused.")
			}
			if supportsLeadSelection(harness.name, description, "fixture-model", "high") {
				t.Fatal("The description accepted an effort it did not offer.")
			}
			description.Modes[0].Id = harness.other
			if supportsLeadSelection(harness.name, description, "fixture-model", "") {
				t.Fatal("The harness did not offer its Automatic review mode.")
			}
		})
	}
}
