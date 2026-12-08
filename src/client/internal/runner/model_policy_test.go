package runner

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func policyStart() *linkv1.StartAgent {
	return &linkv1.StartAgent{Harness: "codex", ModelId: proto.String("gpt-6.1-sol"), EffortId: proto.String("high"), LaunchPolicy: &v1.ModelLaunchPolicy{
		Version: 1, ResolutionId: "resolution", AttemptId: "attempt", CanonicalModel: "gpt-6.1-sol", NormalizedEffort: v1.ModelEffort_MODEL_EFFORT_HIGH,
		RequiredTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD, ApprovedPolicyRevision: "2026-12-08.1",
		RequiredCapabilities: []v1.ModelCapability{v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE},
		ApprovedModel:        &v1.HarnessModelPolicy{Model: &v1.ModelSelection{Harness: "codex", ModelId: "gpt-6.1-sol", CanonicalModel: "gpt-6.1-sol"}, PolicyRevision: "2026-12-08.1", Capabilities: []v1.ModelCapability{v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}, Efforts: []v1.ModelEffort{v1.ModelEffort_MODEL_EFFORT_HIGH}, LaunchTiers: []v1.ModelLaunchTier{v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}},
		Placement:            &v1.ModelPlacement{MachineId: "machine", SignInId: "local:machine:codex", CredentialRevision: 1, RunMode: "acp"},
	}}
}

func TestModelPolicyRejectsBeforeLaunch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*linkv1.StartAgent)
	}{
		{"unsupported version", func(s *linkv1.StartAgent) { s.LaunchPolicy.Version = 2 }},
		{"missing model", func(s *linkv1.StartAgent) { s.ModelId = nil }},
		{"missing effort", func(s *linkv1.StartAgent) { s.EffortId = nil }},
		{"extra high", func(s *linkv1.StartAgent) { s.EffortId = proto.String("xhigh") }},
		{"fast model", func(s *linkv1.StartAgent) { s.ModelId = proto.String("gpt-6.1-sol-fast") }},
		{"fast tier", func(s *linkv1.StartAgent) { s.LaunchPolicy.RequiredTier = v1.ModelLaunchTier_MODEL_LAUNCH_TIER_FAST }},
		{"unknown capability", func(s *linkv1.StartAgent) { s.LaunchPolicy.RequiredCapabilities = []v1.ModelCapability{99} }},
		{"missing approved capability", func(s *linkv1.StartAgent) { s.LaunchPolicy.ApprovedModel.Capabilities = nil }},
		{"missing approved mapping", func(s *linkv1.StartAgent) { s.LaunchPolicy.ApprovedModel = nil }},
		{"missing account", func(s *linkv1.StartAgent) { s.LaunchPolicy.Placement.SignInId = "" }},
		{"different account", func(s *linkv1.StartAgent) { s.SignInId = proto.String("another") }},
		{"different mode", func(s *linkv1.StartAgent) { s.LaunchPolicy.Placement.RunMode = "interactive" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := policyStart()
			tc.change(s)
			if validateModelPolicy(s) == nil {
				t.Fatal("invalid governed launch accepted")
			}
		})
	}
}

func TestModelPolicyObservationsAreSeparate(t *testing.T) {
	s := policyStart()
	if err := validateModelPolicy(s); err != nil {
		t.Fatal(err)
	}
	if _, err := observeModelPolicy(s, sessionChoices{ModelID: "gpt-6-luna", EffortID: "high"}); err == nil {
		t.Fatal("different observed model accepted")
	}
	if _, err := observeModelPolicy(s, sessionChoices{ModelID: "gpt-6.1-sol", EffortID: ""}); err == nil {
		t.Fatal("unknown effort accepted")
	}
	o, err := observeModelPolicy(s, sessionChoices{ModelID: "gpt-6.1-sol", EffortID: "high"})
	if err != nil || o.GetResolutionId() != "resolution" || o.GetPlacement().GetSignInId() != s.LaunchPolicy.Placement.SignInId {
		t.Fatalf("observation: %v %v", o, err)
	}
}

func TestModelPolicyChecksFetchedCredentialRevision(t *testing.T) {
	s := policyStart()
	s.SignInId = proto.String("studio-account")
	s.LaunchPolicy.Placement.SignInId = "studio-account"
	for _, tc := range []struct {
		id       string
		revision uint64
		ok       bool
	}{{"studio-account", 1, true}, {"other", 1, false}, {"studio-account", 2, false}, {"", 0, false}} {
		err := validatePolicyCredentials(s, &harnessSignIn{SignInID: tc.id, CredentialRevision: tc.revision})
		if (err == nil) != tc.ok {
			t.Errorf("account %q revision %d accepted=%t", tc.id, tc.revision, err == nil)
		}
	}
}
