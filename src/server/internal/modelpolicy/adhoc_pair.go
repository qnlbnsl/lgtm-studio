package modelpolicy

import (
	"context"
	"encoding/json"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

// An ad hoc test request names the immutable builder assignment, never a model supplied by a lead.
func (s *Service) resolveAdHocPair(ctx context.Context, tx *store.Tx, r ResolveRequest, test md.Request) (md.Result, string, error) {
	var data, original []byte
	var agent, start, state, pairID string
	if err := tx.QueryRow(ctx, `SELECT resolution,request,agent_id,start_id,state,pair_id FROM model_policy_assignments WHERE id=$1 FOR UPDATE`, r.PairedAssignmentID).Scan(&data, &original, &agent, &start, &state, &pairID); err != nil {
		return md.Result{}, "", ErrAssignment
	}
	b := &v1.ModelResolution{}
	if err := proto.Unmarshal(data, b); err != nil {
		return md.Result{}, "", err
	}
	var saved ResolveRequest
	if err := json.Unmarshal(original, &saved); err != nil {
		return md.Result{}, "", err
	}
	if b.TaskId != "" || saved.Request.Key.Kind != md.Builder || saved.Request.ProjectID != test.ProjectID || state != "active" && state != "completed" || pairID != "" && r.RetryOf == "" {
		return md.Result{}, "", ErrAssignment
	}
	if pairID != "" {
		var valid bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_assignments a JOIN model_policy_attempts o ON o.resolution_id=a.resolution_id WHERE a.pair_id=$1 AND a.resolution_id=$2 AND a.state='cancelled' AND o.state='refused')`, pairID, r.RetryOf).Scan(&valid); err != nil {
			return md.Result{}, "", err
		}
		if !valid {
			return md.Result{}, "", ErrAssignment
		}
	}
	if err := s.VerifiedProcess(ctx, tx, agent, start); err != nil {
		return md.Result{}, "", err
	}
	if err := s.validateExact(ctx, tx, saved, b); err != nil {
		return md.Result{}, "", err
	}
	build, _, err := s.request(ctx, tx, saved.Request)
	if err != nil {
		return md.Result{}, "", err
	}
	build.LocalChoice = nil
	build.ExactChoice = &md.Rung{ID: b.RungId, Harness: b.Selection.Harness, ModelID: b.Selection.ModelId, Canonical: b.Selection.CanonicalModel, Effort: b.Selection.EffortId, Tier: "standard"}
	build.GrantID = b.Id
	build.UseConfiguredRunModes = false
	build.RunMode = b.Placement.RunMode
	build.TargetMachine = b.Placement.MachineId
	build.TargetSignIn = b.Placement.SignInId
	pair, err := s.catalog().ResolvePair(build, test)
	if err != nil || pair.Builder.Selection == nil || pair.Tests.Selection == nil {
		return md.Result{}, "", ErrAssignment
	}
	if pairID != "" {
		data, err := json.Marshal(pair)
		if err != nil {
			return md.Result{}, "", err
		}
		_, err = tx.Exec(ctx, `UPDATE model_policy_pairs SET tests_assignment_id=$2,result=$3 WHERE id=$1 AND NOT blocked`, pairID, r.AssignmentID, data)
		return pair.Tests, pairID, err
	}
	id, err := store.NewID()
	if err != nil {
		return md.Result{}, "", err
	}
	data, err = json.Marshal(pair)
	if err != nil {
		return md.Result{}, "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_pairs(id,build_task_id,tests_task_id,build_revision,tests_revision,result,build_assignment_id,tests_assignment_id) VALUES($1,'','',0,0,$2,$3,$4)`, id, data, b.AssignmentId, r.AssignmentID); err != nil {
		return md.Result{}, "", err
	}
	// Pair membership is runtime evidence. The original builder resolution stays immutable.
	if _, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET pair_id=$2 WHERE id=$1`, b.AssignmentId, id); err != nil {
		return md.Result{}, "", err
	}
	return pair.Tests, id, nil
}

func effectivePairID(ctx context.Context, q Querier, r *v1.ModelResolution) (string, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT nullif(pair_id,'') FROM model_policy_assignments WHERE id=$1),$2)`, r.AssignmentId, r.PairedAssignmentId).Scan(&id)
	return id, err
}
