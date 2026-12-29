package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func (s *Service) ValidateLaunch(ctx context.Context, tx *store.Tx, machine, startID string, start *linkv1.StartAgent) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	if err := CheckRunner(ctx, tx, machine, false); err != nil {
		return err
	}
	p := start.GetLaunchPolicy()
	if p == nil || p.Placement.GetMachineId() != machine {
		return ErrAssignment
	}
	var data, request []byte
	var agent, state, bound string
	err := tx.QueryRow(ctx, `SELECT resolution,request,agent_id,state,start_id FROM model_policy_assignments WHERE resolution_id=$1`, p.ResolutionId).Scan(&data, &request, &agent, &state, &bound)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAssignment
	}
	if err != nil {
		return err
	}
	r := &v1.ModelResolution{}
	if err = proto.Unmarshal(data, r); err != nil {
		return err
	}
	expected, err := s.LaunchPolicy(r)
	if err != nil {
		return err
	}
	if agent != start.AgentId || bound != startID || state != "active" || !proto.Equal(p, expected) || start.Harness != r.Selection.Harness || start.GetModelId() != r.Selection.ModelId || start.GetEffortId() != r.Selection.EffortId {
		return ErrAssignment
	}
	mode := "acp"
	if start.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		mode = "interactive"
	}
	if mode != r.Placement.RunMode {
		return ErrAssignment
	}
	if strings.HasPrefix(r.Placement.SignInId, "local:") {
		if start.SignInId != nil {
			return ErrAssignment
		}
	} else if start.GetSignInId() != r.Placement.SignInId {
		return ErrAssignment
	}
	if err = s.checkAssignmentPair(ctx, tx, r); err != nil {
		return err
	}
	var original ResolveRequest
	if err = json.Unmarshal(request, &original); err != nil {
		return err
	}
	states := []string{"claimed"}
	if original.ResumeBlocked {
		states = append(states, "blocked")
	}
	if err = s.checkTaskBinding(ctx, tx, r, agent, states...); err != nil {
		return err
	}
	if err := s.validateExact(ctx, tx, original, r); err != nil {
		return err
	}
	return s.DispatchAttempt(ctx, tx, r.Id)
}

func (s *Service) validateExact(ctx context.Context, tx *store.Tx, original ResolveRequest, r *v1.ModelResolution) error {
	if err := s.lockInventory(ctx, tx); err != nil {
		return err
	}
	req, _, err := s.request(ctx, tx, original.Request)
	if err != nil {
		return err
	}
	if req.Key.Kind == md.Reviewer {
		if err = s.ReviewContext(ctx, tx, &req, r.TaskId); err != nil {
			return err
		}
	}
	if err = s.bindPairRequest(ctx, tx, r, &req); err != nil {
		return err
	}
	req.ExactChoice = &md.Rung{ID: r.RungId, Harness: r.Selection.Harness, ModelID: r.Selection.ModelId, Canonical: r.Selection.CanonicalModel, Effort: r.Selection.EffortId, Tier: "standard"}
	req.GrantID = r.Id
	req.TargetMachine = r.Placement.MachineId
	req.TargetSignIn = r.Placement.SignInId
	req.UseConfiguredRunModes = false
	req.RunMode = r.Placement.RunMode
	result, err := s.catalog().Resolve(req)
	if err != nil || result.Selection == nil || !SamePlacement(r.Placement, placementPB(result.Selection.Placement)) {
		return ErrAssignment
	}
	return nil
}
