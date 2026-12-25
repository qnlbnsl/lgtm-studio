package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var _ projects.LeadRefresher = (*Service)(nil)

// RefreshWaitingLead reads a lead whose first start waited for a place, and gives it the model and the
// account that it would get now. The choice made with the project can name a sign-in that was renewed
// or a model that the machine no longer offers. The caller holds the lock of the machine.
func (s *Service) RefreshWaitingLead(ctx context.Context, tx *store.Tx, leadID string) (*webv1.Agent, bool, error) {
	lead := &webv1.Agent{Id: leadID, Role: webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD}
	var ownerChat, waits bool
	var mode webv1.RunMode
	var saved []byte
	err := tx.QueryRow(ctx, `
SELECT project_id, machine_id, name, harness, model_id, effort_id, permission_level, sign_in_id, run_mode, model_selection,
    owner_harness_default, state = 'starting' AND start_id IS NULL
FROM agents WHERE id = $1 FOR UPDATE`, leadID).Scan(&lead.ProjectId, &lead.RunnerId, &lead.Name, &lead.Harness, &lead.ModelId, &lead.EffortId,
		&lead.PermissionLevel, &lead.SignInId, &mode, &saved, &ownerChat, &waits)
	if err == nil && !waits || errors.Is(err, pgx.ErrNoRows) {
		return nil, false, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, "The project's first agent does not wait for its start.")
	}
	if err != nil {
		return nil, false, err
	}
	if s.modelPolicy != nil && !ownerChat {
		selection := &webv1.AgentModelSelection{}
		if err := proto.Unmarshal(saved, selection); err != nil {
			return nil, false, err
		}
		first, err := s.modelPolicy.OriginalRequest(ctx, tx, selection.GetRequested().GetId())
		if err != nil {
			return nil, false, err
		}
		resolution, err := s.resolveResumeModels(ctx, tx, lead.RunnerId, leadID, lead.ProjectId, mode, first.Request.TargetSignIn, selection)
		if err != nil {
			if modelpolicy.Refusal(err) || errors.Is(err, errResumeSessionChanged) {
				return nil, false, projects.ErrLeadChoiceUnavailable
			}
			return nil, false, err
		}
		c := resolution.Selection
		lead.Harness, lead.ModelId, lead.EffortId, lead.SignInId = c.Harness, proto.String(c.ModelId), proto.String(c.EffortId), nil
		lead.ModelSelection = &webv1.AgentModelSelection{Requested: resolution}
		if saved, err = proto.Marshal(lead.ModelSelection); err != nil {
			return nil, false, err
		}
		signIn := resolvedSignIn(resolution)
		if signIn != nil {
			lead.SignInId = proto.String(signIn.ID)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET harness = $2, model_id = $3, effort_id = $4, model_selection = $5 WHERE id = $1",
			leadID, lead.Harness, lead.ModelId, lead.EffortId, saved); err != nil {
			return nil, false, err
		}
		return lead, false, recordStartSignIn(ctx, tx, leadID, signIn)
	}
	signIn, err := s.chooseLeadSignIn(ctx, tx, lead.RunnerId, lead.Harness, lead.SignInId)
	if err != nil {
		return nil, false, err
	}
	readDescription := readStartHarnessDescription
	if ownerChat {
		if signIn == nil || signIn.Revision <= 0 {
			return nil, false, projects.ErrLeadSignInUnavailable
		}
		readDescription = readOwnerHarnessDescription
	}
	lead.SignInId = startSignInID(signIn)
	description, err := readDescription(ctx, tx, lead.RunnerId, lead.Harness, lead.GetSignInId())
	if err != nil {
		return nil, false, err
	}
	if ownerChat {
		// The check of the start compares it with the owner's choice of the agent.
		lead.ModelId = s.offeredModel(lead.Harness, description, lead.ModelId)
		if _, err := tx.Exec(ctx, "UPDATE agents SET model_id = $2, owner_model_id = $2 WHERE id = $1", leadID, lead.ModelId); err != nil {
			return nil, false, err
		}
	}
	if lead.Harness == "claude" && signIn == nil || !supportsLeadSelection(lead.Harness, description, lead.GetModelId(), lead.GetEffortId()) {
		return nil, false, projects.ErrLeadChoiceUnavailable
	}
	return lead, ownerChat, recordStartSignIn(ctx, tx, leadID, signIn)
}
