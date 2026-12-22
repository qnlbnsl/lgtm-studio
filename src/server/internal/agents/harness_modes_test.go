package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestHarnessWithNoEffortsRequiresItsAutomaticReviewMode(t *testing.T) {
	t.Parallel()
	for _, harness := range []struct {
		name, mode, other string
	}{
		{"antigravity", "accept-edits", "plan"},
		{"cursor", "agent", "ask"},
	} {
		t.Run(harness.name, func(t *testing.T) {
			t.Parallel()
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

func TestAntigravityDescriptionUsesTheAdvertisedModelAndThinkingLevels(t *testing.T) {
	t.Parallel()
	report := &linkv1.HarnessDescribed{Result: &linkv1.HarnessDescribed_Description{
		Description: &linkv1.HarnessDescription{
			AdapterVersion: "1.5.23", SignedIn: true,
			Modes: []*linkv1.HarnessOption{{Id: "accept-edits"}},
			Models: []*linkv1.HarnessModel{
				{Id: "gemini-4-hydrogen", Efforts: []*linkv1.HarnessOption{{Id: "high"}}},
				{Id: "gemini-4-hydrogen-high"},
				{Id: "fast-fixture", Label: "Fixture (Fast)"},
			},
		},
	}}
	description := harnessChoiceResult("antigravity", report).GetDescription()
	if len(description.GetModels()) != 1 || !supportsLeadSelection("antigravity", description, "gemini-4-hydrogen", "high") {
		t.Fatal("The picker should admit Hydrogen with its separate High option and omit fast and legacy identifiers.")
	}
	if supportsLeadSelection("antigravity", description, "gemini-4-hydrogen", "xhigh") {
		t.Fatal("The picker accepted a thinking level that this account did not advertise.")
	}
	report.GetDescription().Models = report.GetDescription().Models[1:]
	if result := harnessChoiceResult("antigravity", report); result.GetDescription() != nil {
		t.Fatal("A description with only filtered models should be unavailable.")
	}
}
