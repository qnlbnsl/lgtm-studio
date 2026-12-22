package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestCodexLeadChoice(t *testing.T) {
	t.Parallel()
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

func TestHarnessChoicePreservesModelEvidence(t *testing.T) {
	t.Parallel()
	m := &linkv1.HarnessModel{Id: "sol", CanonicalModel: proto.String("reported-identity"), NormalizedEffort: v1.ModelEffort_MODEL_EFFORT_HIGH, FixedEffortSemantics: v1.ModelEffort_MODEL_EFFORT_MEDIUM, LaunchTiers: []v1.ModelLaunchTier{v1.ModelLaunchTier_MODEL_LAUNCH_TIER_FAST}}
	r := &linkv1.HarnessDescribed{Harness: "codex", Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{AdapterVersion: "2.12.1", SignedIn: true, Modes: []*linkv1.HarnessOption{{Id: "agent"}}, Models: []*linkv1.HarnessModel{m}}}}
	got := harnessChoiceResult("codex", r).GetDescription().GetModels()[0]
	if got.GetCanonicalModel() != m.GetCanonicalModel() || got.NormalizedEffort != m.NormalizedEffort || got.FixedEffortSemantics != m.FixedEffortSemantics || !proto.Equal(&v1.HarnessModel{LaunchTiers: got.LaunchTiers}, &v1.HarnessModel{LaunchTiers: m.LaunchTiers}) {
		t.Fatalf("The stored inventory dropped model evidence: %v", got)
	}
}
