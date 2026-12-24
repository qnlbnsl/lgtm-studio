package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func (s *Service) resolveTaskPair(ctx context.Context, tx *store.Tx, r ResolveRequest, req md.Request) (md.Result, string, error) {
	other, err := s.TaskRequest(ctx, tx, r.PairedTaskID)
	if err != nil {
		return md.Result{}, "", err
	}
	otherReq, _, err := s.request(ctx, tx, other.Request)
	if err != nil {
		return md.Result{}, "", err
	}
	// A counterpart is reserved from the same placement inventory. Its eventual start rechecks its own actual target.
	prior, e := s.TaskResolution(ctx, tx, r.PairedTaskID)
	if e != nil {
		return md.Result{}, "", e
	}
	KeepLocal(&otherReq, prior)
	otherReq.RunMode = req.RunMode
	build, test := req, otherReq
	buildID, testID := r.TaskID, r.PairedTaskID
	buildRev, testRev := r.ClassificationRevision, other.ClassificationRevision
	if req.Key.Kind == md.TestWriter {
		build, test = otherReq, req
		buildID, testID = testID, buildID
		buildRev, testRev = testRev, buildRev
	}
	pair, err := s.catalog().ResolvePair(build, test)
	if err != nil || pair.Builder.Selection == nil || pair.Tests.Selection == nil {
		return md.Result{}, "", ErrAssignment
	}
	var id string
	var data []byte
	var blocked bool
	err = tx.QueryRow(ctx, `SELECT id,result,blocked FROM model_policy_pairs WHERE build_task_id=$1 AND tests_task_id=$2 AND build_revision=$3 AND tests_revision=$4 ORDER BY created_at DESC,id DESC LIMIT 1`, buildID, testID, buildRev, testRev).Scan(&id, &data, &blocked)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return md.Result{}, "", err
	}
	if err == nil {
		old := md.PairResult{}
		if err = json.Unmarshal(data, &old); err != nil {
			return md.Result{}, "", err
		}
		var held bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_assignments WHERE pair_id=$1 AND state IN ('active','completed'))`, id).Scan(&held); err != nil {
			return md.Result{}, "", err
		}
		if blocked && held {
			return md.Result{}, "", ErrAssignment
		}
		if !blocked && samePairIdentity(old, pair) {
			if req.Key.Kind == md.Builder {
				return pair.Builder, id, nil
			}
			return pair.Tests, id, nil
		}
		if held {
			// A cleaned-up retry may replace its own unstarted seat while retaining the counterpart.
			var failed bool
			if r.RetryOf != "" {
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_assignments a JOIN model_policy_attempts o ON o.resolution_id=a.resolution_id WHERE a.pair_id=$1 AND a.resolution_id=$2 AND a.state='cancelled' AND o.state='refused')`, id, r.RetryOf).Scan(&failed); err != nil {
					return md.Result{}, "", err
				}
			}
			otherSame := samePairSeat(old.Builder.Selection, pair.Builder.Selection)
			if req.Key.Kind == md.Builder {
				otherSame = samePairSeat(old.Tests.Selection, pair.Tests.Selection)
			}
			if !failed || blocked || !otherSame {
				return md.Result{}, "", ErrAssignment
			}
			data, err = json.Marshal(pair)
			if err != nil {
				return md.Result{}, "", err
			}
			if _, err = tx.Exec(ctx, `UPDATE model_policy_pairs SET result=$2 WHERE id=$1`, id, data); err != nil {
				return md.Result{}, "", err
			}
			if req.Key.Kind == md.Builder {
				return pair.Builder, id, nil
			}
			return pair.Tests, id, nil
		}
	}
	id, err = store.NewID()
	if err != nil {
		return md.Result{}, "", err
	}
	data, err = json.Marshal(pair)
	if err != nil {
		return md.Result{}, "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_pairs(id,build_task_id,tests_task_id,build_revision,tests_revision,result) VALUES($1,$2,$3,$4,$5,$6)`, id, buildID, testID, buildRev, testRev, data); err != nil {
		return md.Result{}, "", err
	}
	if req.Key.Kind == md.Builder {
		return pair.Builder, id, nil
	}
	return pair.Tests, id, nil
}
func samePairIdentity(a, b md.PairResult) bool {
	same := func(x, y *md.Selection) bool {
		return x != nil && y != nil && x.Canonical == y.Canonical && x.Rung.Harness == y.Rung.Harness && x.Rung.ModelID == y.Rung.ModelID && x.Rung.Effort == y.Rung.Effort
	}
	return same(a.Builder.Selection, b.Builder.Selection) && same(a.Tests.Selection, b.Tests.Selection)
}
func (s *Service) checkAssignmentPair(ctx context.Context, q Querier, r *v1.ModelResolution) error {
	id, err := effectivePairID(ctx, q, r)
	if err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	var blocked bool
	var build, test, ba, ta string
	var br, tr uint64
	if err := q.QueryRow(ctx, `SELECT blocked,build_task_id,tests_task_id,build_revision,tests_revision,build_assignment_id,tests_assignment_id FROM model_policy_pairs WHERE id=$1`, id).Scan(&blocked, &build, &test, &br, &tr, &ba, &ta); err != nil {
		return err
	}
	if blocked {
		return ErrAssignment
	}
	if ba != "" {
		var valid bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_assignments WHERE id=$1 AND pair_id=$2 AND state IN ('active','completed'))`, ba, id).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return ErrAssignment
		}
		return nil
	}
	var currentB, currentT uint64
	if err := q.QueryRow(ctx, `SELECT b.classification_revision,t.classification_revision FROM tasks b,tasks t WHERE b.id=$1 AND t.id=$2`, build, test).Scan(&currentB, &currentT); err != nil {
		return err
	}
	if currentB != br || currentT != tr {
		return ErrAssignment
	}
	return nil
}

func (s *Service) revalidateObservedPair(ctx context.Context, tx *store.Tx, r *v1.ModelResolution) error {
	id, err := effectivePairID(ctx, tx, r)
	if err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	var data []byte
	var buildID, testID, ba, ta string
	if err := tx.QueryRow(ctx, `SELECT result,build_task_id,tests_task_id,build_assignment_id,tests_assignment_id FROM model_policy_pairs WHERE id=$1 FOR UPDATE`, id).Scan(&data, &buildID, &testID, &ba, &ta); err != nil {
		return err
	}
	pair := md.PairResult{}
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}
	type seat struct {
		agent, start string
		r            *v1.ModelResolution
	}
	rows, err := tx.Query(ctx, `SELECT agent_id,start_id,resolution FROM model_policy_assignments WHERE pair_id=$1 AND state IN ('active','completed','blocked') ORDER BY created_at,id`, id)
	if err != nil {
		return err
	}
	seats, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (seat, error) {
		var a seat
		var data []byte
		err := row.Scan(&a.agent, &a.start, &data)
		if err != nil {
			return a, err
		}
		a.r = &v1.ModelResolution{}
		err = proto.Unmarshal(data, a.r)
		return a, err
	})
	if err != nil {
		return err
	}
	build, test := pair.Builder.Selection.Rung, pair.Tests.Selection.Rung
	invalid := false
	for _, seat := range seats {
		a, err := s.Selection(ctx, tx, seat.agent, seat.start)
		if err != nil {
			return err
		}
		if a != nil && a.ModelDiscrepancy {
			invalid = true
		}
		if a == nil || len(a.Observations) == 0 {
			continue
		}
		o := a.Observations[len(a.Observations)-1].GetSelection()
		if o == nil || o.CanonicalModel == "" {
			invalid = true
			continue
		}
		rung := md.Rung{Harness: o.Harness, ModelID: o.ModelId, Canonical: o.CanonicalModel, Effort: o.EffortId, Tier: "standard"}
		if o.LaunchTier != v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD {
			invalid = true
		}
		if ba != "" && seat.r.AssignmentId == ba || ba == "" && seat.r.TaskId == buildID {
			build = rung
		} else if ta != "" && seat.r.AssignmentId == ta || ta == "" && seat.r.TaskId == testID {
			test = rung
		}
	}
	if !invalid && s.catalog().CheckPair(build, test, pair.Builder.Key, pair.Tests.Key) == nil {
		return nil
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_pairs SET blocked=true WHERE id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='blocked',blocking_reason='The observed builder and test identities cannot satisfy this pair. Both seats require a verified rerun.' WHERE pair_id=$1 AND state IN ('active','completed')`, id); err != nil {
		return err
	}
	for _, seat := range seats {
		a, err := s.Selection(ctx, tx, seat.agent, seat.start)
		if err != nil {
			return err
		}
		if a != nil {
			a.ModelDiscrepancy = true
			a.BlockingReason = "The observed builder and test identities invalidate both seats. A verified new launch and rerun are required."
			data, err := proto.Marshal(a)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "UPDATE model_policy_agent_selections SET selection=$3 WHERE agent_id=$1 AND start_id=$2", seat.agent, seat.start, data); err != nil {
				return err
			}
		}
		if err = s.invalidateProcessTasks(ctx, tx, seat.agent, seat.start); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) bindPairRequest(ctx context.Context, q Querier, r *v1.ModelResolution, req *md.Request) error {
	if err := s.checkAssignmentPair(ctx, q, r); err != nil {
		return err
	}
	if r.PairedAssignmentId == "" || req.Key.Kind != md.TestWriter {
		return nil
	}
	var data []byte
	if err := q.QueryRow(ctx, `SELECT result FROM model_policy_pairs WHERE id=$1`, r.PairedAssignmentId).Scan(&data); err != nil {
		return err
	}
	pair := md.PairResult{}
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}
	req.BuilderModel = pair.Builder.Selection.Canonical
	return nil
}

func samePairSeat(x, y *md.Selection) bool {
	return x != nil && y != nil && x.Canonical == y.Canonical && x.Rung.Harness == y.Rung.Harness && x.Rung.ModelID == y.Rung.ModelID && x.Rung.Effort == y.Rung.Effort
}
