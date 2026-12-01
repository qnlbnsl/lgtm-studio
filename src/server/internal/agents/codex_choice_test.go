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
	if !leadHarness("codex") || !leadHarness("claude") || leadHarness("gemini") {
		t.Fatal("the lead harnesses are not Claude Code and Codex")
	}
}
