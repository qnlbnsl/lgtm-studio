package agents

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
	t.Parallel()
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
			t.Parallel()
			s := policyStart()
			tc.change(s)
			if validateModelPolicy(s) == nil {
				t.Fatal("invalid governed launch accepted")
			}
		})
	}
}

func TestModelPolicyObservationsAreSeparate(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
		// The owner reads that the sign-in changed, not that the harness refused a choice.
		if want := linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED; err != nil && startupReason(err) != want {
			t.Errorf("account %q revision %d ended with %v, want %v", tc.id, tc.revision, startupReason(err), want)
		}
	}
}

func TestGovernedSessionRetainsFirstObservedDrift(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	s.LaunchPolicy.ApprovedModel.ProfileId = "owner-1"
	observed, err := observeModelPolicy(s, sessionChoices{ModelID: s.GetModelId()})
	if err != nil || observed.GetSelection().GetEffortId() != "fixed" {
		t.Fatalf("missing fixed effort: %v", err)
	}
	if _, err = observeModelPolicy(s, sessionChoices{ModelID: s.GetModelId(), EffortID: "low"}); err == nil {
		t.Fatal("silently accepted effort drift")
	}
}

func TestGovernedACPConfigurationDriftStopsFutureInput(t *testing.T) {
	t.Parallel()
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

// The launch contract names the canonical model. The pinned adapter still receives its alias.
func TestGovernedClaudeAliasConfiguration(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name, version, offered string
		ok                     bool
	}{
		{"verified alias", "0.113.0", "opus", true},
		{"unknown adapter version", "0.114.0", "opus", false},
		{"missing adapter version", "", "opus", false},
		{"exact identifier", "0.114.0", "claude-opus-5-5", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			config := func(mode, model string) []acpFields {
				c := acpFixtureConfig(mode, model, "medium")
				c[1] = acpSelect("model", "model", model, acpChoice("default", "Default"), acpChoice(tc.offered, "Opus 5.5"))
				return c
			}
			script := acpScript{}.initializeVersion(tc.version).expect("session/new", nil).
				reply(acpFields{"sessionId": acpFixtureSession, "configOptions": config("default", "default")}).
				config("mode", "auto", config("auto", "default"))
			if tc.ok {
				script = script.config("model", tc.offered, config("auto", tc.offered)).config("effort", "medium", config("auto", tc.offered)).turn(acpFixtureGoal).reply(acpFields{"stopReason": "end_turn"})
			}
			f := build.start(t, script)
			start := policyStart()
			start.Harness = "claude"
			start.ModelId = proto.String("claude-opus-5-5")
			start.EffortId = proto.String("medium")
			start.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
			start.LaunchPolicy.CanonicalModel = "claude-opus-5-5"
			start.LaunchPolicy.NormalizedEffort = v1.ModelEffort_MODEL_EFFORT_MEDIUM
			start.LaunchPolicy.Placement.SignInId = "studio-account"
			start.SignInId = proto.String("studio-account")
			start.LaunchPolicy.ApprovedModel.Model = &v1.ModelSelection{Harness: "claude", ModelId: "claude-opus-5-5", CanonicalModel: "claude-opus-5-5"}
			start.LaunchPolicy.ApprovedModel.Efforts = []v1.ModelEffort{v1.ModelEffort_MODEL_EFFORT_MEDIUM}
			start.LaunchPolicy.ApprovedModel.AdapterAliases = []*v1.ModelAdapterAlias{{AdapterVersion: "0.113.0", ModelId: "opus"}}
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			choices, err := session.configure(f.ctx, start)
			if !tc.ok {
				if err == nil {
					t.Fatal("An unknown adapter version accepted the alias.")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := session.setModelPolicy(start); err != nil {
				t.Fatal(err)
			}
			observed, err := observeModelPolicy(start, choices)
			if err != nil || observed.Selection.ModelId != tc.offered || observed.Selection.CanonicalModel != "claude-opus-5-5" || observed.AdapterVersion != tc.version {
				t.Fatalf("The raw adapter identity or version was lost: %v %v", observed, err)
			}
			requireACPPrompt(t, f, session, acpFixtureGoal, OutputOptions{})
		})
	}
}

func TestOwnerChatUsesAdvertisedOptionVerbatim(t *testing.T) {
	t.Parallel()
	const id = "provider/preview-v9"
	start := &linkv1.StartAgent{Harness: "claude", ModelId: proto.String(id), EffortId: proto.String("medium"), OwnerAccountRevision: 1,
		SignInId: proto.String("019b0000-0000-7000-8000-000000000002"), PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW}
	if err := validateModelPolicy(start); err != nil {
		t.Fatal(err)
	}
	mixed := proto.CloneOf(start)
	mixed.LaunchPolicy = policyStart().LaunchPolicy
	if validateModelPolicy(mixed) == nil {
		t.Fatal("manual choice also authorized a team policy")
	}
	config := func(mode, model string) []acpFields {
		c := acpFixtureConfig(mode, model, "medium")
		c[1] = acpSelect("model", "model", model, acpChoice("default", "Default"), acpChoice(id, "New preview"))
		return c
	}
	script := acpScript{}.initializeVersion("0.999.0").expect("session/new", nil).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": config("default", "default")}).
		config("mode", "auto", config("auto", "default")).
		config("model", id, config("auto", id)).config("effort", "medium", config("auto", id)).
		turn(acpFixtureGoal).reply(acpFields{"stopReason": "end_turn"})
	f := buildACPFixture(t).start(t, script)
	session, err := openSession(f.ctx, f.guard, f.dir)
	requireACPSession(t, session, err)
	choices, err := session.configure(f.ctx, start)
	if err != nil || choices.ModelID != id || choices.EffortID != "medium" {
		t.Fatalf("choices %v: %v", choices, err)
	}
	requireACPPrompt(t, f, session, acpFixtureGoal, OutputOptions{})
}
