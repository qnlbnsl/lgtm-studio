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
	if err := CheckRunner(ctx, tx, machine, false); errors.Is(err, ErrAssignment) {
		return ErrPlacementPending
	} else if err != nil {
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
	// A completed assignment may reopen only its saved session without
	// work, for example to file a closing report. Active tasks still need
	// their holder, classification and review checks at dispatch.
	moved, err := continued(ctx, tx, r.AssignmentId)
	if err != nil {
		return err
	}
	if moved && (start.GetResumeSessionId() == "" || start.Goal != "" || start.OpeningTurn != 0 || start.ImportLead && !start.KeepCheckout) {
		return ErrAssignment
	}
	if agent != start.AgentId || bound != startID || state != "active" && !(moved && state == "completed") || !proto.Equal(p, expected) || start.Harness != r.Selection.Harness || start.GetModelId() != r.Selection.ModelId || start.GetEffortId() != r.Selection.EffortId {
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
	var original ResolveRequest
	if err = json.Unmarshal(request, &original); err != nil {
		return err
	}
	if moved && state == "active" && r.TaskId != "" {
		// The subject, authors or holder can change while the start is queued.
		_, current, err := s.newestAssignment(ctx, tx, agent, startID)
		if err != nil {
			return err
		}
		// A blocked task stays with its worker, so the wake that brings the answer goes on (issue 2568).
		original.ResumeBlocked = current.ResumeBlocked
	}
	if state == "active" {
		if err = s.checkAssignmentPair(ctx, tx, r); err != nil {
			return err
		}
		states := []string{"claimed"}
		if original.ResumeBlocked {
			states = append(states, "blocked")
		}
		if err = s.checkTaskBinding(ctx, tx, r, agent, states...); err != nil {
			return err
		}
	}
	if err := s.validateExact(ctx, tx, original, r, state == "active", moved); err != nil {
		return err
	}
	return s.DispatchAttempt(ctx, tx, r.Id)
}

func (s *Service) validateExact(ctx context.Context, tx *store.Tx, original ResolveRequest, r *v1.ModelResolution, work, continuing bool) error {
	selected, _, err := s.exactSelection(ctx, tx, original, r, work, continuing)
	if err != nil {
		return err
	}
	if !SamePlacement(r.Placement, placementPB(selected.Placement)) {
		if continuing {
			return ErrPlacementPending
		}
		return ErrAssignment
	}
	return nil
}

// exactSelection checks the granted model, machine and account of a resolution against the current hard
// policy and inventory. Preferences alone cannot replace a granted assignment. A review that gets work
// reads its authors again, and otherwise its saved authors count.
func (s *Service) exactSelection(ctx context.Context, tx *store.Tx, original ResolveRequest, r *v1.ModelResolution, work, continuing bool) (*md.Selection, *v1.ModelSourceRevisions, error) {
	if err := s.lockInventory(ctx, tx); err != nil {
		return nil, nil, err
	}
	req, src, err := s.requestFor(ctx, tx, original.Request, continuing)
	if err != nil {
		return nil, nil, err
	}
	if work && req.Key.Kind == md.Reviewer {
		if err = s.ReviewContext(ctx, tx, &req, r.TaskId); err != nil {
			return nil, nil, err
		}
	}
	if err = s.bindPairRequest(ctx, tx, r, &req); err != nil {
		return nil, nil, err
	}
	req.ExactChoice = &md.Rung{ID: r.RungId, Harness: r.Selection.Harness, ModelID: r.Selection.ModelId, Canonical: r.Selection.CanonicalModel, Effort: r.Selection.EffortId, Tier: "standard"}
	// The stored assignment, rather than a caller-supplied identifier, is the authority here.
	req.GrantID = r.Id
	req.TargetMachine = r.Placement.MachineId
	req.TargetSignIn = r.Placement.SignInId
	req.UseConfiguredRunModes = false
	req.RunMode = r.Placement.RunMode
	result, err := s.catalog().Resolve(req)
	if err != nil || result.Selection == nil {
		// Exact choices have one rung. A hard policy rejection happens
		// before any placement is tried and must not be retried as usage.
		if continuing && err == nil && len(result.Rejections) == 1 {
			refusal := result.Rejections[0]
			if refusal.MachineID != "" || refusal.Code == "no_eligible_machine" {
				return nil, nil, ErrPlacementPending
			}
		}
		return nil, nil, ErrAssignment
	}
	return result.Selection, src, nil
}
