package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// An idle agent gives its process back and goes on later in the same session (agents/idle_release.go).
// That is no new assignment, so its newest assignment moves to the new start with the model, the machine
// and the account that it has. Only the credential and the inventory may be newer.

// ErrPlacementPending means only the machine, its inventory or the account
// must become available again. Other assignment refusals need a new decision.
var ErrPlacementPending = fmt.Errorf("placement pending: %w", ErrAssignment)

// newestAssignment reads the assignment that the agent's process works or worked under last.
func (s *Service) newestAssignment(ctx context.Context, q Querier, agent, start string) (*v1.ModelResolution, ResolveRequest, error) {
	var original ResolveRequest
	var data, request []byte
	var bound, state string
	err := q.QueryRow(ctx, `SELECT resolution,request,start_id,state FROM model_policy_assignments WHERE agent_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, agent).Scan(&data, &request, &bound, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, original, ErrAssignment
	}
	if err != nil {
		return nil, original, err
	}
	if bound != start || state != "active" && state != "completed" {
		return nil, original, ErrAssignment
	}
	r := &v1.ModelResolution{}
	if err = proto.Unmarshal(data, r); err != nil {
		return nil, original, err
	}
	// A one-start permission cannot move to a second process. Keep that
	// reviewer running until its work ends.
	if r.UserModelGrantId != "" || r.ReviewExceptionGrantId != "" {
		return nil, original, ErrAssignment
	}
	if err = json.Unmarshal(request, &original); err != nil {
		return nil, original, err
	}
	if state == "active" && r.TaskId != "" {
		held, err := s.ResumeTaskRequest(ctx, q, agent, r.TaskId)
		if err != nil {
			return nil, original, err
		}
		if held.ClassificationRevision != r.ClassificationRevision ||
			held.ReviewedSubjectID != original.ReviewedSubjectID ||
			!slices.Equal(held.Request.AuthorVendors, original.Request.AuthorVendors) {
			return nil, original, ErrAssignment
		}
		original.ResumeBlocked = held.ResumeBlocked
	}
	return r, original, nil
}

// CanContinue reports whether the assignment of the agent's running start can move to a later one.
func (s *Service) CanContinue(ctx context.Context, q Querier, agent, start string) (bool, error) {
	if _, _, err := s.newestAssignment(ctx, q, agent, start); errors.Is(err, ErrAssignment) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	err := s.VerifiedProcess(ctx, q, agent, start)
	if errors.Is(err, ErrAssignment) {
		return false, nil
	}
	return err == nil, err
}

// ContinueResolution prepares the next start of the agent's assignment. Current hard policy still
// decides, as it does for a message to a running process, and preferences alone do not.
func (s *Service) ContinueResolution(ctx context.Context, tx *store.Tx, agent, start string) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	r, original, err := s.newestAssignment(ctx, tx, agent, start)
	if err != nil {
		return nil, err
	}
	if err = s.VerifiedProcess(ctx, tx, agent, start); err != nil {
		return nil, err
	}
	if original.ResumeBlocked {
		return nil, ErrAssignment
	}
	if err = s.checkAssignmentPair(ctx, tx, r); err != nil {
		return nil, err
	}
	if err = CheckRunner(ctx, tx, r.Placement.MachineId, false); errors.Is(err, ErrAssignment) {
		return nil, ErrPlacementPending
	} else if err != nil {
		return nil, err
	}
	selected, src, err := s.exactSelection(ctx, tx, original, r, false, true)
	if err != nil {
		return nil, err
	}
	out := proto.CloneOf(r)
	out.Sources, out.Placement, out.ApprovedPolicyRevision = src, placementPB(selected.Placement), selected.PolicyRevision
	if out.Id, err = store.NewID(); err != nil {
		return nil, err
	}
	if out.AttemptId, err = store.NewID(); err != nil {
		return nil, err
	}
	original.LaunchID, original.AttemptID = out.AttemptId, out.AttemptId
	request, err := json.Marshal(original)
	if err != nil {
		return nil, err
	}
	data, err := proto.Marshal(out)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_resolutions(id,launch_id,attempt_id,request,resolution) VALUES($1,$2,$3,$4,$5)`, out.Id, original.LaunchID, out.AttemptId, request, data); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_attempts(resolution_id,state) VALUES($1,'prepared')`, out.Id)
	return out, err
}

// BindContinuation moves the assignment to the start that ContinueResolution prepared. A finished
// assignment stays finished.
func (s *Service) BindContinuation(ctx context.Context, tx *store.Tx, agent, start string, r *v1.ModelResolution) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO model_policy_released_starts(assignment_id,start_id,resolution_id)
 SELECT id,start_id,resolution_id FROM model_policy_assignments WHERE id=$1 AND agent_id=$2`, r.AssignmentId, agent); err != nil {
		return err
	}
	data, err := proto.Marshal(r)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE model_policy_assignments SET start_id=$3,resolution_id=$4,resolution=$5,
 request=(SELECT request FROM model_policy_resolutions WHERE id=$4) WHERE id=$1 AND agent_id=$2`, r.AssignmentId, agent, start, r.Id, data)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrAssignment
	}
	selection, err := proto.Marshal(&v1.AgentModelSelection{Requested: r})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_agent_selections(agent_id,start_id,selection) VALUES($1,$2,$3)`, agent, start, selection)
	if err == nil && r.TaskId != "" && s.taskChanged != nil {
		err = s.taskChanged(ctx, tx, r.TaskId)
	}
	return err
}

// continued reports whether the assignment moved from an earlier start to its current one.
func continued(ctx context.Context, q Querier, assignment string) (bool, error) {
	var moved bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_released_starts WHERE assignment_id=$1)`, assignment).Scan(&moved)
	return moved, err
}

// releasedStart reports whether a binding names an earlier start of its assignment, whose session the
// current start goes on with.
func releasedStart(ctx context.Context, q Querier, b *v1.ModelContinuationBinding) (bool, error) {
	var released bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_released_starts WHERE assignment_id=$1 AND start_id=$2 AND resolution_id=$3)`, b.AssignmentId, b.ActiveLaunchId, b.AssignmentResolutionId).Scan(&released)
	return released, err
}

// SameAssignment reports whether two bindings name the same assignment of an agent, also when the
// agent released its process between them.
func SameAssignment(a, b *v1.ModelContinuationBinding) bool {
	return a != nil && b != nil && a.RecipientAgentId == b.RecipientAgentId && a.AssignmentId == b.AssignmentId && a.ClassificationRevision == b.ClassificationRevision
}

// RestoreContinuation returns an unobserved wake's assignment to the start
// that did the work. A reported model, including a mismatch, stays on record.
func (s *Service) RestoreContinuation(ctx context.Context, tx *store.Tx, agent, start, previous string) (bool, error) {
	if err := Lock(ctx, tx); err != nil {
		return false, err
	}
	selection, err := s.Selection(ctx, tx, agent, start)
	if err != nil || selection == nil || len(selection.Observations) != 0 {
		return false, err
	}
	r := selection.Requested
	var old string
	err = tx.QueryRow(ctx, `SELECT resolution_id FROM model_policy_released_starts
 WHERE assignment_id=$1 AND start_id=$2`, r.AssignmentId, previous).Scan(&old)
	if err != nil {
		return false, err
	}
	if err = s.VerifiedProcess(ctx, tx, agent, previous); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE model_policy_assignments SET start_id=$4,resolution_id=$5,
 resolution=(SELECT resolution FROM model_policy_resolutions WHERE id=$5),
 request=(SELECT request FROM model_policy_resolutions WHERE id=$5)
 WHERE id=$1 AND agent_id=$2 AND start_id=$3 AND resolution_id=$6`, r.AssignmentId, agent, start, previous, old, r.Id)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if _, err = s.EndAttempt(ctx, tx, r.Id); err != nil {
		return false, err
	}
	// The previous start is current again. A retry can release it again.
	if _, err = tx.Exec(ctx, "DELETE FROM model_policy_released_starts WHERE assignment_id=$1 AND start_id=$2", r.AssignmentId, previous); err != nil {
		return false, err
	}
	if r.TaskId != "" && s.taskChanged != nil {
		err = s.taskChanged(ctx, tx, r.TaskId)
	}
	return true, err
}
