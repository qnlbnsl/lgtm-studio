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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

var _ projects.LeadRefresher = (*Service)(nil)

// ModelListArrives reports whether the machine still has to describe the harness, or any harness without one.
// The answer decides whether the machine offers what a start asks for.
func (s *Service) ModelListArrives(ctx context.Context, tx *store.Tx, machineID, harness string) (bool, error) {
	var arrives bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM link_commands l JOIN harness_choices c ON c.machine_id = l.machine_id AND c.describe_command_id = l.id
WHERE l.machine_id = $1 AND ($2 = '' OR c.harness = $2) AND c.present AND l.outcome IS NULL AND l.expires_at > clock_timestamp())`,
		machineID, harness).Scan(&arrives)
	return arrives, err
}

// RefreshWaitingLead reads a lead whose first start waited for a place, and gives it the model and the
// account that it would get now. The choice made with the project can name a sign-in that was renewed
// or a model that the machine no longer offers. The caller holds the lock of the machine.
func (s *Service) RefreshWaitingLead(ctx context.Context, tx *store.Tx, leadID string) (*webv1.Agent, bool, error) {
	lead := &webv1.Agent{Id: leadID, Role: webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD}
	var ownerChat, waits bool
	var ownerPick string
	var mode webv1.RunMode
	var saved []byte
	var ownerModel *string
	err := tx.QueryRow(ctx, `
SELECT project_id, machine_id, name, harness, model_id, effort_id, permission_level, sign_in_id, run_mode, model_selection,
    owner_harness_default, owner_model_id, coalesce(owner_sign_in_id, ''), state = 'starting' AND start_id IS NULL
FROM agents WHERE id = $1 FOR UPDATE`, leadID).Scan(&lead.ProjectId, &lead.RunnerId, &lead.Name, &lead.Harness, &lead.ModelId, &lead.EffortId,
		&lead.PermissionLevel, &lead.SignInId, &mode, &saved, &ownerChat, &ownerModel, &ownerPick, &waits)
	if err == nil && !waits || errors.Is(err, pgx.ErrNoRows) {
		return nil, false, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, "The project's first agent does not wait for its start.")
	}
	if err != nil {
		return nil, false, err
	}
	if s.modelPolicy != nil && !ownerChat {
		waiting := &webv1.AgentModelSelection{}
		if err := proto.Unmarshal(saved, waiting); err != nil {
			return nil, false, err
		}
		first, err := s.modelPolicy.OriginalRequest(ctx, tx, waiting.GetRequested().GetId())
		if err != nil {
			return nil, false, err
		}
		// The owner's pick decides alone, also after it was removed or turned off.
		if known, err := s.startStanding(ctx, tx, lead.RunnerId, "", first.OwnerSignIn); err != nil {
			return nil, false, err
		} else if known.Refused != "" {
			return nil, false, refusedSignIn(known)
		}
		resolution, err := s.resolveResumeModels(ctx, tx, lead.RunnerId, leadID, lead.ProjectId, mode, first.Request.TargetSignIn, waiting, true)
		if err != nil {
			if modelpolicy.Refusal(err) {
				return nil, false, s.leadUnavailable(ctx, tx, lead.RunnerId, first.Request.TargetHarness, first.Request.TargetSignIn, nil, nil, true)
			}
			return nil, false, err
		}
		c := resolution.Selection
		if c == nil {
			if err := s.unresolved(ctx, tx, lead.RunnerId, first.Request.TargetHarness, first.Request.TargetSignIn, resolution); err != nil {
				return nil, false, err
			}
			// The accounts of the order can be gone since the start began to wait for one of them.
			if err := s.unresolved(ctx, tx, lead.RunnerId, lead.Harness, "", resolution); err != nil && first.Request.TargetHarness == "" && first.Request.TargetSignIn == "" {
				return nil, false, err
			}
			// A usage limit ends by itself.
			if code := webv1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED; workerRejectedFor(resolution, code) {
				return nil, false, &projects.LeadWaits{Reason: workerChoiceReasons[code], Harness: lead.Harness, SignInID: lead.GetSignInId()}
			}
			return nil, false, s.leadUnavailable(ctx, tx, lead.RunnerId, first.Request.TargetHarness, first.Request.TargetSignIn, nil, resolution, true)
		}
		if waiting.GetRequested().GetSelection() == nil && resolution.Placement.RunMode == "interactive" {
			lead.RunMode = modeInteractive
			if err := saveInitialRunMode(ctx, tx, leadID, modeInteractive); err != nil {
				return nil, false, err
			}
		}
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
	var signIn *SignInChoice
	readDescription := readStartHarnessDescription
	if ownerChat {
		readDescription = readOwnerHarnessDescription
		signIn, err = s.chooseOwnerSignIn(ctx, tx, lead.RunnerId, lead.Harness, ownerPick, lead.GetSignInId(), ownerModel, lead.EffortId)
	} else if known, standing := s.startStanding(ctx, tx, lead.RunnerId, lead.Harness, lead.GetSignInId()); standing != nil {
		err = standing
	} else if known.Refused != "" {
		err = refusedSignIn(known)
	} else {
		signIn, err = s.chooseLeadSignIn(ctx, tx, lead.RunnerId, lead.Harness, lead.SignInId)
	}
	if err != nil {
		return nil, false, err
	}
	lead.SignInId = startSignInID(signIn)
	description, err := readDescription(ctx, tx, lead.RunnerId, lead.Harness, lead.GetSignInId())
	if err != nil {
		return nil, false, err
	}
	if ownerChat {
		lead.ModelId = s.offeredModel(lead.Harness, description, ownerModel)
		if _, err := tx.Exec(ctx, "UPDATE agents SET model_id = $2 WHERE id = $1", leadID, lead.ModelId); err != nil {
			return nil, false, err
		}
	}
	if lead.Harness == "claude" && signIn == nil || !supportsLeadSelection(lead.Harness, description, lead.GetModelId(), lead.GetEffortId()) {
		return nil, false, s.leadUnavailable(ctx, tx, lead.RunnerId, lead.Harness, lead.GetSignInId(), description, nil, true)
	}
	if ownerChat && !selection.LevelsOf(description).Offers(lead.PermissionLevel) {
		return nil, false, selection.ErrLevelNotOffered
	}
	return lead, ownerChat, recordStartSignIn(ctx, tx, leadID, signIn)
}
