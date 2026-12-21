package harnesssettings

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestInteractiveDefaultsKeepModelAndEffort(t *testing.T) {
	t.Parallel()
	settings, err := checkSettings(&webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
		Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE, ModelId: new("fixture-model"), EffortId: new("high"),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	row := settings.GetHarnesses()[0]
	if row.GetRunMode() != webv1.RunMode_RUN_MODE_INTERACTIVE || row.GetModelId() != "fixture-model" || row.GetEffortId() != "high" {
		t.Fatalf("Claude default = %v, %v", settings, err)
	}
}

func TestInteractiveRequiresProvenHarnessAndMachine(t *testing.T) {
	t.Parallel()
	found := &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
		{Name: "claude", Interactive: true, Version: new("2.1.331")},
		{Name: "codex", Interactive: true, Version: new("1")},
	}}
	if got := support("claude", found); got != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE {
		t.Fatalf("Claude with the keeper = %v", got)
	}
	if got := support("claude", nil); got != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_MACHINE_UNSUPPORTED {
		t.Fatalf("Claude without the keeper = %v", got)
	}
	if got := support("codex", found); got != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_HARNESS_UNPROVEN {
		t.Fatalf("Codex with an unproven lifecycle = %v", got)
	}
}
