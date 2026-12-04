package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCodexLeadChoice(t *testing.T) {
	report := func(harness string, modes ...string) *linkv1.HarnessDescribed {
		description := &linkv1.HarnessDescription{AdapterVersion: "2.12.1", SignedIn: true}
		for _, mode := range modes {
			description.Modes = append(description.Modes, &linkv1.HarnessOption{Id: mode, Label: mode})
		}
		return &linkv1.HarnessDescribed{Harness: harness, Result: &linkv1.HarnessDescribed_Description{Description: description}}
	}
	if choice := harnessChoiceResult("codex", report("codex", "read-only", "agent")); choice.GetDescription() == nil {
		t.Fatal("a signed-in Codex description that offers its Automatic review mode was refused")
	}
	if choice := harnessChoiceResult("codex", report("codex", "auto")); choice.GetDescription() != nil {
		t.Fatal("a Codex description without its Automatic review mode was accepted")
	}
	if choice := harnessChoiceResult("claude", report("claude", "auto")); choice.GetDescription() == nil {
		t.Fatal("a signed-in Claude Code description was refused")
	}
	for _, harness := range []string{"claude", "codex", "antigravity", "cursor"} {
		if !leadHarness(harness) {
			t.Errorf("%s cannot be selected for a lead.", harness)
		}
	}
	if leadHarness("unknown") {
		t.Error("An unknown harness could be selected for a lead.")
	}
}
