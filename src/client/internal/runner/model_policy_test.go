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

func TestGovernedSessionRetainsFirstObservedDrift(t *testing.T) {
	s := &acpSession{}
	s.setModelPolicy(policyStart())
	if err := s.recordGovernedChoices(acpCurrentChoices{model: "gpt-6-luna", effort: "high"}); err == nil {
		t.Fatal("model drift did not end the session")
	}
	_ = s.recordGovernedChoices(acpCurrentChoices{model: "gpt-6.1-sol", effort: "high"})
	if o := s.modelObservation(); o.GetSelection().GetModelId() != "gpt-6-luna" {
		t.Fatalf("matching later update erased drift: %v", o)
	}
}

func TestGovernedPolicyChecksLatestConfigurationBeforePrompt(t *testing.T) {
	s := &acpSession{}
	s.choices.configure(acpConfig{Current: "gpt-6-luna"}, acpConfig{Current: "high"})
	if err := s.setModelPolicy(policyStart()); err == nil {
		t.Fatal("A configuration change before policy attachment escaped observation.")
	}
	if s.checkModelPolicy() == nil || s.modelObservation().GetSelection().GetModelId() != "gpt-6-luna" {
		t.Fatal("The drift did not block subsequent prompts.")
	}
}

func TestModelPolicyFixedEffortRequiresVerifiedCeiling(t *testing.T) {
	s := policyStart()
	s.EffortId = proto.String("fixed")
	s.LaunchPolicy.NormalizedEffort = v1.ModelEffort_MODEL_EFFORT_FIXED
	s.LaunchPolicy.ApprovedModel.Efforts = []v1.ModelEffort{v1.ModelEffort_MODEL_EFFORT_FIXED}
	if validateModelPolicy(s) == nil {
		t.Fatal("Unknown fixed effort semantics bypassed the effort ceiling.")
	}
	s.LaunchPolicy.ApprovedModel.FixedEffortSemantics = v1.ModelEffort_MODEL_EFFORT_HIGH
	if err := validateModelPolicy(s); err != nil {
		t.Fatalf("Verified fixed effort was refused: %v", err)
	}
}

func TestGovernedACPConfigurationDriftStopsFutureInput(t *testing.T) {
	build := buildACPFixture(t)
	update := acpFields{"method": "session/update", "params": acpFields{"sessionId": acpFixtureSession, "update": acpFields{"sessionUpdate": "config_option_update", "configOptions": acpFixtureConfig("auto", "remote", "high")}}}
	f := build.start(t, acpAutoScript().turn(acpFixtureGoal).frame(update))
	session := f.autoSession(t)
	start := policyStart()
	start.ModelId = proto.String("local")
	start.EffortId = proto.String("medium")
	start.LaunchPolicy.NormalizedEffort = v1.ModelEffort_MODEL_EFFORT_MEDIUM
	start.LaunchPolicy.ApprovedModel.Model.ModelId = "local"
	start.LaunchPolicy.ApprovedModel.Efforts = []v1.ModelEffort{v1.ModelEffort_MODEL_EFFORT_MEDIUM}
	if err := session.setModelPolicy(start); err != nil {
		t.Fatal(err)
	}
	requireACPPrompt(t, f, session, acpFixtureGoal, OutputOptions{})
	select {
	case <-session.done:
	case <-f.ctx.Done():
		t.Fatal("The session did not stop after configuration drift.")
	}
	if o := session.modelObservation(); o.GetSelection().GetModelId() != "remote" || o.GetSelection().GetEffortId() != "high" {
		t.Fatalf("The adapter's actual configuration was lost: %v", o)
	}
	if _, err := session.prompt(f.ctx, "Another task.", OutputOptions{}); err == nil {
		t.Fatal("A prompt reached the discrepant session.")
	}
	prompts := 0
	for _, frame := range f.wire.frames(t) {
		if frame.Method == "session/prompt" {
			prompts++
		}
	}
	if prompts != 1 {
		t.Fatalf("The discrepant adapter received %d prompts, want only its original prompt.", prompts)
	}
}
