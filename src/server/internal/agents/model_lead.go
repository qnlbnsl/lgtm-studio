package agents

import (
	"context"
	"errors"
	"slices"
	"strings"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func (s *Service) ResolveLeadModels(ctx context.Context, tx *store.Tx, lead *v1.Agent, msg *v1.CreateProjectRequest) error {
	if err := s.signInRefusal(ctx, tx, lead.RunnerId, "", msg.GetSignInId()); err != nil {
		return err
	}
	if s.modelPolicy == nil {
		return nil
	}
	if projects.OwnerHarnessDefault(ctx) {
		if err := modelpolicy.CheckOwnerOptions(ctx, tx, lead.RunnerId, lead.ModelId != nil || lead.EffortId != nil); err != nil {
			return projects.ErrLeadChoiceUnavailable
		}
		return nil
	}
	if err := modelpolicy.CheckRunner(ctx, tx, lead.RunnerId, false); err != nil {
		return projects.ErrLeadChoiceUnavailable
	}
	_, fromAgent := projects.AgentStart(ctx)
	if fromAgent {
		if msg.ModelOverrides != nil || msg.Harness != "" || msg.ModelId != nil || msg.EffortId != nil {
			return modelpolicy.ErrAssignment
		}
	} else if err := s.modelPolicy.InitializeProject(ctx, tx, lead.ProjectId, lead.RunnerId, msg); err != nil {
		if modelpolicy.Refusal(err) {
			return projects.ErrLeadChoiceUnavailable
		}
		return err
	}
	role := v1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	if msg.Kind == v1.ProjectKind_PROJECT_KIND_REPOSITORY {
		role = v1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
	}
	req, err := modelpolicy.WorkRequest(role, msg.WorkArea, 0, nil)
	if err != nil {
		return err
	}
	req.ImportPlanning = projects.ImportPlanning(ctx)
	req.ProjectID = lead.ProjectId
	req.TargetMachine = lead.RunnerId
	req.TargetSignIn = msg.GetSignInId()
	if req.ImportPlanning {
		req.TargetHarness = msg.Harness
	}
	if msg.GetRunMode() == v1.RunMode_RUN_MODE_UNSPECIFIED {
		req.UseConfiguredRunModes, req.RunMode = true, ""
	}
	if msg.GetRunMode() == v1.RunMode_RUN_MODE_INTERACTIVE {
		req.RunMode = "interactive"
	}
	run := modelpolicy.ResolveRequest{Request: req, AssignmentID: lead.Id, LaunchID: lead.Id}
	r, err := s.modelPolicy.ResolveInTx(ctx, tx, run)
	if err != nil {
		return err
	}
	if r.Selection == nil {
		cause := error(projects.ErrLeadChoiceUnavailable)
		if refusal := s.blockedOrder(ctx, tx, lead.RunnerId, msg.Harness, r); refusal != nil {
			cause = refusal
		}
		return s.modelPolicy.RefusedStart(ctx, tx, r, cause)
	}
	lead.Harness = r.Selection.Harness
	lead.ModelId = proto.String(r.Selection.ModelId)
	lead.EffortId = proto.String(r.Selection.EffortId)
	lead.SignInId = nil
	if !strings.HasPrefix(r.Placement.SignInId, "local:") {
		lead.SignInId = proto.String(r.Placement.SignInId)
	}
	lead.ModelSelection = &v1.AgentModelSelection{Requested: r}
	return nil
}

// blockedOrder names the sign-in that kept an order from every model: the one of the named harness, or
// without a harness, the first of the order.
func (s *Service) blockedOrder(ctx context.Context, tx *store.Tx, machine, harness string, r *v1.ModelResolution) error {
	if harness != "" {
		return s.signInRefusal(ctx, tx, machine, harness, "")
	}
	for _, rejection := range append(slices.Clone(r.Rejections), r.UnavailableShippedSuggestions...) {
		switch rejection.Code {
		case v1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_SIGN_IN, v1.ModelRejectionCode_MODEL_REJECTION_CODE_ACCOUNT_BLOCKED:
			if !validSignInID(rejection.GetSignInId()) {
				continue
			}
			if err := s.signInRefusal(ctx, tx, machine, "", rejection.SignInId); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) LeadLaunchPolicy(lead *v1.Agent) (*v1.ModelLaunchPolicy, error) {
	if s.modelPolicy == nil {
		return nil, nil
	}
	return s.modelPolicy.LaunchPolicy(lead.GetModelSelection().GetRequested())
}

func (s *Service) syncModelSelection(ctx context.Context, tx *store.Tx, agent, start string) error {
	if s.modelPolicy == nil {
		return nil
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agent, start)
	if err != nil || selection == nil {
		return err
	}
	binding, err := s.modelPolicy.Binding(ctx, tx, agent)
	if err != nil && !errors.Is(err, modelpolicy.ErrAssignment) {
		return err
	}
	selection.ContinuationBinding = binding
	data, err := proto.Marshal(selection)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET model_selection=$2 WHERE id=$1 AND start_id=$3", agent, data, start)
	if err != nil || !selection.ModelDiscrepancy {
		return err
	}
	var a signInAgent
	err = tx.QueryRow(ctx, "SELECT id,machine_id,start_id,state FROM agents WHERE id=$1 AND start_id=$2", agent, start).Scan(&a.ID, &a.MachineID, &a.StartID, &a.State)
	if err != nil {
		return err
	}
	if a.State == "failed" || a.State == "stopped" {
		return nil
	}
	machine, err := s.registry.Lock(ctx, tx, a.MachineID)
	if err != nil {
		return err
	}
	if err = s.retireWaitingMessages(ctx, tx, agent, waitingRetirement{answers: true, otherMessages: true}); err != nil {
		return err
	}
	return s.stopForSignIn(ctx, tx, machine, a, "model_discrepancy")
}

// OwnerModelChoice keeps previously unknown adapter options local to an
// owner-started conversation. No role or project defaults are inferred.
func (s *Service) OwnerModelChoice(ctx context.Context, tx *store.Tx, msg *v1.CreateProjectRequest) (bool, error) {
	if _, automated := projects.AgentStart(ctx); automated || s.modelPolicy == nil || msg.ModelOverrides != nil || msg.GetRunMode() != modeACP ||
		msg.GetSignInId() == "" || msg.Harness == "" || (msg.ModelId == nil && msg.EffortId == nil) {
		return false, nil
	}
	desc, err := readOwnerHarnessDescription(ctx, tx, msg.RunnerId, msg.Harness, msg.GetSignInId())
	if err != nil || desc == nil {
		return false, err
	}
	if s.modelPolicy.GovernedOption(msg.Harness, desc.AdapterVersion, msg.GetModelId(), msg.GetEffortId()) {
		return false, nil
	}
	return supportsLeadSelection(msg.Harness, desc, msg.GetModelId(), msg.GetEffortId()), nil
}
