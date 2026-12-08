package runner

import (
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// validateModelPolicy runs before any process, credentials or checkout are opened.
// The server supplies approved permissions; adapter output only establishes availability.
func validateModelPolicy(s *linkv1.StartAgent) error {
	p := s.GetLaunchPolicy()
	if p == nil {
		return nil
	} // Retained legacy sessions are not new governed assignments.
	if p.Version != 1 || proto.Size(p) > 2048 ||
		!acpIdentifier(p.ResolutionId, 128) || !acpIdentifier(p.AttemptId, 128) ||
		!acpIdentifier(p.CanonicalModel, 128) || !acpIdentifier(p.ApprovedPolicyRevision, 128) ||
		!acpIdentifier(s.GetModelId(), 128) || s.EffortId == nil ||
		p.RequiredTier != v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD ||
		len(p.RequiredCapabilities) == 0 || len(p.RequiredCapabilities) > 6 ||
		p.Placement.GetMachineId() == "" || p.Placement.GetSignInId() == "" || p.Placement.GetCredentialRevision() == 0 {
		return acpChoiceRefused
	}
	m := p.GetApprovedModel()
	if m.GetPolicyRevision() != p.ApprovedPolicyRevision || m.GetModel().GetHarness() != s.Harness || m.GetModel().GetModelId() != s.GetModelId() || m.GetModel().GetCanonicalModel() != p.CanonicalModel || !slices.Contains(m.GetEfforts(), p.NormalizedEffort) || !slices.Contains(m.GetLaunchTiers(), p.RequiredTier) {
		return acpChoiceRefused
	}
	seen := map[v1.ModelCapability]bool{}
	for _, c := range p.RequiredCapabilities {
		if c < v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE || c > v1.ModelCapability_MODEL_CAPABILITY_REVIEWS || seen[c] || !slices.Contains(m.Capabilities, c) {
			return acpChoiceRefused
		}
		seen[c] = true
	}
	if normalizedPolicyEffort(s.GetEffortId()) != p.NormalizedEffort || p.NormalizedEffort == v1.ModelEffort_MODEL_EFFORT_UNSPECIFIED {
		return acpChoiceRefused
	}
	model := strings.ToLower(s.GetModelId())
	if !HarnessModelAllowed(s.Harness, s.GetModelId()) || strings.Contains(model, "fast") || strings.Contains(model, "turbo") {
		return acpChoiceRefused
	}
	mode := "acp"
	if interactiveStart(s) {
		mode = "interactive"
	}
	if p.Placement.RunMode != mode {
		return acpChoiceRefused
	}
	local := strings.HasPrefix(p.Placement.SignInId, "local:")
	if local {
		if p.Placement.SignInId != "local:"+p.Placement.MachineId+":"+s.Harness || s.SignInId != nil {
			return acpChoiceRefused
		}
	} else if s.GetSignInId() != p.Placement.SignInId {
		return acpChoiceRefused
	}
	return nil
}

func normalizedPolicyEffort(e string) v1.ModelEffort {
	switch e {
	case "low":
		return v1.ModelEffort_MODEL_EFFORT_LOW
	case "medium":
		return v1.ModelEffort_MODEL_EFFORT_MEDIUM
	case "high":
		return v1.ModelEffort_MODEL_EFFORT_HIGH
	}
	return v1.ModelEffort_MODEL_EFFORT_UNSPECIFIED
}

func observeModelPolicy(s *linkv1.StartAgent, c sessionChoices) (*v1.ModelObservedSelection, error) {
	p := s.GetLaunchPolicy()
	if p == nil {
		return nil, nil
	}
	if err := validateModelPolicy(s); err != nil {
		return nil, err
	}
	// A requested alias alone is no evidence of canonical identity.
	if c.ModelID != s.GetModelId() || (c.ModelID != p.CanonicalModel && !slices.Contains(p.ApprovedModel.VerifiedAliases, c.ModelID)) || normalizedPolicyEffort(c.EffortID) != p.NormalizedEffort {
		return nil, acpChoiceRefused
	}
	return &v1.ModelObservedSelection{ResolutionId: p.ResolutionId, Selection: &v1.ModelSelection{Harness: s.Harness, ModelId: c.ModelID, CanonicalModel: p.CanonicalModel, Effort: normalizedPolicyEffort(c.EffortID), EffortId: c.EffortID, LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, Placement: proto.CloneOf(p.Placement), ObservedAt: timestamppb.Now()}, nil
}

func generationStart(q *linkv1.GenerateText) *linkv1.StartAgent {
	return &linkv1.StartAgent{Harness: q.GetHarness(), ModelId: proto.String(q.GetModelId()), EffortId: q.EffortId, SignInId: q.SignInId, LaunchPolicy: q.LaunchPolicy, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}
}

func validateGenerationPolicy(q *linkv1.GenerateText) error {
	if q.GetLaunchPolicy() == nil {
		return nil
	}
	if !slices.Contains(q.LaunchPolicy.RequiredCapabilities, v1.ModelCapability_MODEL_CAPABILITY_WRITES_MESSAGES) || q.LaunchPolicy.Placement.GetRunMode() != "acp" {
		return acpChoiceRefused
	}
	return validateModelPolicy(generationStart(q))
}

// Credential evidence comes from GetSignIn, before any harness receives a prompt.
func validatePolicyCredentials(s *linkv1.StartAgent, material *harnessSignIn) error {
	p := s.GetLaunchPolicy()
	if p == nil {
		return nil
	}
	if strings.HasPrefix(p.Placement.GetSignInId(), "local:") {
		if material != nil && material.SignInID != "" {
			return acpChoiceRefused
		}
		return nil
	}
	if material == nil || material.SignInID != p.Placement.GetSignInId() || material.CredentialRevision != p.Placement.GetCredentialRevision() {
		return acpChoiceRefused
	}
	return nil
}
