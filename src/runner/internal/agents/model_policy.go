package agents

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// rememberLocal runs under the start lock before checkout or credential
// access. A later command for the same agent cannot drop the boundary,
// even after the runner restarts. A new runner checks the signed-in link's
// launch policy against its own machine and the pinned local provider.
func (r *Runner) rememberLocal(start *linkv1.StartAgent) error {
	folder := filepath.Join(r.dir, "local-agents")
	name := fmt.Sprintf("%x", sha256.Sum256([]byte(start.AgentId)))
	_, err := os.Lstat(filepath.Join(folder, name))
	if err == nil {
		if !start.GetLaunchPolicy().GetLocalOnly() {
			return acpChoiceRefused
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return errGuardJournal
	}
	if !start.GetLaunchPolicy().GetLocalOnly() {
		return nil
	}
	if r.dir == "" || os.MkdirAll(folder, 0700) != nil || writePrivateFile(folder, name, []byte("local")) != nil {
		return errGuardJournal
	}
	return nil
}

// validateModelPolicy runs before any process, credentials or checkout are opened.
// The server supplies approved permissions; adapter output only establishes availability.
func validateModelPolicy(s *linkv1.StartAgent) error {
	p := s.GetLaunchPolicy()
	if p.GetLocalOnly() != (s.GetHarness() == openCodeHarness) || s.GetHarness() == openCodeHarness && (p == nil || s.SignInId != nil || interactiveStart(s) || p.GetApprovedModel().GetModel().GetVendor() != "local") {
		return acpChoiceRefused
	}
	if s.GetOwnerAccountRevision() != 0 && (p != nil || !validSignInID(s.GetSignInId()) ||
		s.ModelId != nil && (!acpIdentifier(s.GetModelId(), 128) || !HarnessModelAllowed(s.Harness, s.GetModelId())) ||
		s.EffortId != nil && !acpIdentifier(s.GetEffortId(), 128) || s.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE) {
		return acpChoiceRefused
	}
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
	if p.NormalizedEffort == v1.ModelEffort_MODEL_EFFORT_FIXED && (m.FixedEffortSemantics < v1.ModelEffort_MODEL_EFFORT_LOW || m.FixedEffortSemantics > v1.ModelEffort_MODEL_EFFORT_HIGH) || m.RequiresInteractive && !interactiveStart(s) {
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
	if p.LocalOnly && !local {
		return acpChoiceRefused
	}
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
	case "fixed":
		return v1.ModelEffort_MODEL_EFFORT_FIXED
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
	if fixedProfile(s) && c.EffortID == "" {
		c.EffortID = "fixed"
	}
	canonical := ""
	if c.ModelID == p.CanonicalModel || slices.Contains(p.ApprovedModel.VerifiedAliases, c.ModelID) || c.ModelID == p.ApprovedModel.GetModel().GetModelId() {
		canonical = p.CanonicalModel
	}
	for _, alias := range p.ApprovedModel.AdapterAliases {
		if alias.AdapterVersion == c.AdapterVersion && alias.ModelId == c.ModelID {
			canonical = p.CanonicalModel
		}
	}
	o := &v1.ModelObservedSelection{AdapterVersion: c.AdapterVersion, ResolutionId: p.ResolutionId, Selection: &v1.ModelSelection{Harness: s.Harness, ModelId: c.ModelID, CanonicalModel: canonical, Effort: normalizedPolicyEffort(c.EffortID), EffortId: c.EffortID, LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, Placement: proto.CloneOf(p.Placement), ObservedAt: timestamppb.Now()}
	if canonical == "" || normalizedPolicyEffort(c.EffortID) != p.NormalizedEffort {
		return o, acpDiagnostic{acpChoiceRefused, "The live model or effort did not match the server’s approved selection."}
	}
	return o, nil
}

func generationStart(q *linkv1.GenerateText) *linkv1.StartAgent {
	return &linkv1.StartAgent{Harness: q.GetHarness(), ModelId: proto.String(q.GetModelId()), EffortId: q.EffortId, SignInId: q.SignInId, LaunchPolicy: q.LaunchPolicy, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}
}

func validateGenerationPolicy(q *linkv1.GenerateText) error {
	if q.GetLaunchPolicy() == nil {
		if q.GetHarness() == openCodeHarness {
			return acpChoiceRefused
		}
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
	if material == nil || material.SignInID != p.Placement.GetSignInId() || !material.coversRevision(p.Placement.GetCredentialRevision()) {
		return acpDiagnostic{acpChoiceRefused, "The sign-in or its revision changed after the server selected the account."}
	}
	return nil
}

// The first discrepancy survives later matching configuration reports until this process ends.
func (s *acpSession) setModelPolicy(start *linkv1.StartAgent) error {
	s.choices.mu.Lock()
	defer s.choices.mu.Unlock()
	s.choices.policy = proto.CloneOf(start)
	if s.choices.configured {
		return s.recordGovernedChoicesLocked(s.choices.current)
	}
	return nil
}
func (s *acpSession) recordGovernedChoices(c acpCurrentChoices) error {
	s.choices.mu.Lock()
	defer s.choices.mu.Unlock()
	return s.recordGovernedChoicesLocked(c)
}
func (s *acpSession) recordGovernedChoicesLocked(c acpCurrentChoices) error {
	if s.choices.policy == nil || s.choices.policy.LaunchPolicy == nil {
		return nil
	}
	if s.choices.policyBlocked {
		return acpChoiceRefused
	}
	o, err := observeModelPolicy(s.choices.policy, sessionChoices{ModelID: c.model, EffortID: c.effort, AdapterVersion: s.version})
	s.choices.observation = o
	s.choices.policyBlocked = err != nil
	return err
}
func (s *acpSession) checkModelPolicy() error {
	s.choices.mu.Lock()
	defer s.choices.mu.Unlock()
	if s.choices.policyBlocked {
		return acpChoiceRefused
	}
	return nil
}
func (s *acpSession) modelObservation() *v1.ModelObservedSelection {
	if s == nil {
		return nil
	}
	s.choices.mu.Lock()
	defer s.choices.mu.Unlock()
	return proto.CloneOf(s.choices.observation)
}

// A profile with no effort menu records "fixed" in policy, but there is no
// adapter option to send. A new selectable effort still requires observation.
func fixedProfile(s *linkv1.StartAgent) bool {
	return s.GetLaunchPolicy().GetApprovedModel().GetProfileId() != "" && s.GetLaunchPolicy().GetNormalizedEffort() == v1.ModelEffort_MODEL_EFFORT_FIXED
}
