package agents

import (
	"context"
	"errors"
	"strings"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func (s *Service) ResolveLeadModels(ctx context.Context, tx *store.Tx, lead *v1.Agent, msg *v1.CreateProjectRequest) error {
	// Only a pick of the owner limits the lead to its account.
	picked := projects.PickedSignIn(msg)
	limit := ""
	if picked == "" && msg.SignInId != nil {
		limit = msg.Harness
	}
	if known, err := s.startStanding(ctx, tx, lead.RunnerId, limit, picked); err != nil {
		return err
	} else if known.Gone {
		return ErrLeadSignInUnavailable
	} else if known.Refused != "" {
		return refusedSignIn(known)
	}
	if s.modelPolicy == nil {
		return nil
	}
	if _, ownerDefault := projects.OwnerHarnessDefault(ctx); ownerDefault {
		if err := modelpolicy.CheckOwnerOptions(ctx, tx, lead.RunnerId, lead.ModelId != nil || lead.EffortId != nil); err != nil {
			if !modelpolicy.Refusal(err) {
				return err
			}
			return projects.ErrLeadChoiceUnavailable
		}
		choice, err := s.chooseOwnerSignIn(ctx, tx, lead.RunnerId, lead.Harness, picked, lead.GetSignInId(), lead.ModelId, lead.EffortId)
		if err == nil {
			lead.SignInId = startSignInID(choice)
		}
		return err
	}
	if err := modelpolicy.CheckRunner(ctx, tx, lead.RunnerId, false); err != nil {
		if !modelpolicy.Refusal(err) {
			return err
		}
		return s.leadUnavailable(ctx, tx, lead.RunnerId, msg.Harness, picked, nil, nil, false)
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
	req.TargetSignIn, req.TargetHarness = picked, limit
	if req.ImportPlanning {
		req.TargetHarness = msg.Harness
	}
	if msg.GetRunMode() == v1.RunMode_RUN_MODE_UNSPECIFIED {
		req.UseConfiguredRunModes, req.RunMode = true, ""
	}
	if msg.GetRunMode() == v1.RunMode_RUN_MODE_INTERACTIVE {
		req.RunMode = "interactive"
	}
	run := modelpolicy.ResolveRequest{Request: req, AssignmentID: lead.Id, LaunchID: lead.Id, OwnerSignIn: picked}
	var r *v1.ModelResolution
	err = tx.Savepoint(ctx, func(child *store.Tx) error {
		if r, err = s.modelPolicy.ResolveInTx(ctx, child, run); err != nil || r.Selection != nil {
			return err
		}
		cause := s.unresolved(ctx, child, lead.RunnerId, msg.Harness, picked, r)
		if waits := (*projects.LeadWaits)(nil); errors.As(cause, &waits) {
			return waits
		}
		if cause == nil {
			cause = s.leadUnavailable(ctx, child, lead.RunnerId, msg.Harness, picked, nil, r, false)
		}
		return s.modelPolicy.RefusedStart(ctx, child, r, cause)
	})
	if waits := (*projects.LeadWaits)(nil); errors.As(err, &waits) {
		// The order is resolved when the answer is there. Until then the lead has its request, and no model.
		id, err := s.modelPolicy.KeepRequest(ctx, tx, run)
		if err != nil {
			return err
		}
		lead.ModelSelection = &v1.AgentModelSelection{Requested: &v1.ModelResolution{Id: id}}
		lead.Harness, lead.SignInId = waits.Harness, &waits.SignInID
		return waits
	}
	if err != nil {
		return err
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
	return supportsLeadSelection(msg.Harness, desc, deref(s.offeredModel(msg.Harness, desc, msg.ModelId)), msg.GetEffortId()), nil
}

// offeredModel returns the name under which an account offers a chosen model. A start without a
// launch policy compares its model with the account's own list, and the adapter of the account can
// know the catalog's model by a short name only, such as opus.
func (s *Service) offeredModel(harness string, description *v1.HarnessDescription, model *string) *string {
	if s.modelPolicy == nil || model == nil || *model == "" {
		return model
	}
	return new(s.modelPolicy.OfferedOption(harness, description, *model))
}
