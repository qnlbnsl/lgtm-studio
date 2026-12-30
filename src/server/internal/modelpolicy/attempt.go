package modelpolicy

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

// DispatchAttempt records uncertainty before transport. Only numbered cleanup or a verified
// start can reconcile it. A timeout, disconnect, or replay never authorizes another choice.
func (s *Service) DispatchAttempt(ctx context.Context, tx *store.Tx, resolution string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM model_policy_attempts WHERE resolution_id=$1 FOR UPDATE`, resolution).Scan(&state); err != nil {
		return err
	}
	if state == "refused" || state == "exhausted" || state == "ended" {
		return ErrAssignment
	}
	_, err := tx.Exec(ctx, `UPDATE model_policy_attempts SET state='uncertain',updated_at=transaction_timestamp() WHERE resolution_id=$1 AND state='prepared'`, resolution)
	return err
}

// RefuseAttempt accepts only a definitive, cleaned-up failure before an AgentStarted report.
func (s *Service) RefuseAttempt(ctx context.Context, tx *store.Tx, resolution, reason string) error {
	if reason != "quota_exhausted" && reason != "account_blocked" {
		return ErrAssignment
	}
	return s.recordRefusal(ctx, tx, resolution, reason)
}

// A refused attempt with no provider refusal means the runner could
// not find the model before launch. The account remains eligible.
const noProviderRefusal = ""

func (s *Service) recordRefusal(ctx context.Context, tx *store.Tx, resolution, reason string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	var state, old string
	if err := tx.QueryRow(ctx, `SELECT state,refusal FROM model_policy_attempts WHERE resolution_id=$1 FOR UPDATE`, resolution).Scan(&state, &old); err != nil {
		return err
	}
	if state == "started" || state == "exhausted" || state == "refused" && old != reason {
		return ErrAssignment
	}
	_, err := tx.Exec(ctx, `UPDATE model_policy_attempts SET state='refused',refusal=$2,updated_at=transaction_timestamp() WHERE resolution_id=$1`, resolution, reason)
	return err
}

func (s *Service) RetryAttempt(ctx context.Context, tx *store.Tx, resolution string) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	var state string
	var next *string
	if err := tx.QueryRow(ctx, `SELECT state,retry_resolution_id FROM model_policy_attempts WHERE resolution_id=$1 FOR UPDATE`, resolution).Scan(&state, &next); err != nil {
		return nil, err
	}
	if state != "refused" {
		return nil, ErrAssignment
	}
	if next != nil {
		var data []byte
		if err := tx.QueryRow(ctx, `SELECT resolution FROM model_policy_resolutions WHERE id=$1`, *next).Scan(&data); err != nil {
			return nil, err
		}
		r := &v1.ModelResolution{}
		err := proto.Unmarshal(data, r)
		return r, err
	}
	original, err := s.OriginalRequest(ctx, tx, resolution)
	if err != nil {
		return nil, err
	}
	// A refused wake cannot replace the author with another model.
	if moved, err := continued(ctx, tx, original.AssignmentID); err != nil {
		return nil, err
	} else if moved {
		return nil, ErrAssignment
	}
	// An exact owner grant authorizes its original start only.
	if original.Request.ExactChoice != nil || original.Request.GrantID != "" || original.Request.ReviewException != nil {
		return nil, ErrAssignment
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	original.AttemptID, original.AssignmentID = id, id
	original.RetryOf = resolution
	if _, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='cancelled' WHERE resolution_id=$1 AND state='active'`, resolution); err != nil {
		return nil, err
	}
	r, err := s.ResolveInTx(ctx, tx, original)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_attempts SET retry_resolution_id=$2 WHERE resolution_id=$1`, resolution, r.Id); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='cancelled' WHERE resolution_id=$1 AND state='active'`, resolution)
	return r, err
}

func (s *Service) applyAttemptRefusals(ctx context.Context, q Querier, launch string, req *md.Request) error {
	rows, err := q.Query(ctx, `SELECT r.resolution,a.refusal FROM model_policy_attempts a JOIN model_policy_resolutions r ON r.id=a.resolution_id WHERE r.launch_id=$1 AND a.state='refused'`, launch)
	if err != nil {
		return err
	}
	type refusal struct {
		r      *v1.ModelResolution
		reason string
	}
	failures, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (refusal, error) {
		var f refusal
		var data []byte
		err := row.Scan(&data, &f.reason)
		if err != nil {
			return f, err
		}
		f.r = &v1.ModelResolution{}
		err = proto.Unmarshal(data, f.r)
		return f, err
	})
	if err != nil {
		return err
	}
	for i, p := range req.Inventory {
		for _, f := range failures {
			b := f.r.Placement
			if b == nil || p.MachineID != b.MachineId || p.SignInID != b.SignInId || p.CredentialRevision != b.CredentialRevision || p.Harness != f.r.Selection.Harness {
				continue
			}
			switch f.reason {
			case "account_blocked":
				req.Inventory[i].Blocked = true
			case "quota_exhausted":
				req.Inventory[i].ExhaustedModels = append(req.Inventory[i].ExhaustedModels, f.r.Selection.ModelId)
			case noProviderRefusal:
				req.Inventory[i].Models = slices.DeleteFunc(slices.Clone(req.Inventory[i].Models), func(m md.AdvertisedModel) bool {
					return m.ModelID == f.r.Selection.ModelId
				})
			}
		}
	}
	return nil
}

// EndAttempt records numbered cleanup without inferring an eligibility failure or advancing a ladder.
// It reports whether this call ended the attempt.
func (s *Service) EndAttempt(ctx context.Context, tx *store.Tx, resolution string) (bool, error) {
	if err := Lock(ctx, tx); err != nil {
		return false, err
	}
	result, err := tx.Exec(ctx, `UPDATE model_policy_attempts SET state='ended',updated_at=transaction_timestamp() WHERE resolution_id=$1 AND state IN ('prepared','uncertain')`, resolution)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() == 1, nil
}

// CancelUndispatchedStart releases only an exact reservation rejected before
// its first dispatch. A replay may already be in flight and must reconcile.
func (s *Service) CancelUndispatchedStart(ctx context.Context, tx *store.Tx, agent, start string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	// SQLite cannot nest an UPDATE in a common table expression.
	// The policy lock and unique active assignment keep both writes atomic.
	var resolution string
	err := tx.QueryRow(ctx, `UPDATE model_policy_attempts SET state='ended', updated_at=transaction_timestamp()
    WHERE state='prepared' AND resolution_id=(
        SELECT resolution_id FROM model_policy_assignments
        WHERE agent_id=$1 AND start_id=$2 AND task_id<>'' AND state='active'
    ) RETURNING resolution_id`, agent, start).Scan(&resolution)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='cancelled'
    WHERE resolution_id=$1 AND agent_id=$2 AND start_id=$3 AND state='active'
      AND NOT EXISTS (SELECT 1 FROM model_policy_released_starts WHERE assignment_id=model_policy_assignments.id)`, resolution, agent, start)
	return err
}

// CancelUnworkedStart releases the assignment of a start that ended before its agent could do any work, so
// the agent is no author of its task. The caller proves the end and ends the attempt first. A runner
// reports a refused account read or worktree only before it launches a process (issue 2567). A stop
// without a start report comes before the first answer of the model (issue 2748). Any other failure can
// follow a write and keeps the assignment, and so does an observed model.
func (s *Service) CancelUnworkedStart(ctx context.Context, tx *store.Tx, agent, start string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	selection, err := s.Selection(ctx, tx, agent, start)
	if err != nil || selection == nil || len(selection.Observations) > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='cancelled'
    WHERE resolution_id=$1 AND agent_id=$2 AND start_id=$3 AND task_id<>'' AND state='active'
      AND NOT EXISTS (SELECT 1 FROM model_policy_released_starts WHERE assignment_id=model_policy_assignments.id)
      AND EXISTS (SELECT FROM model_policy_attempts WHERE resolution_id=$1 AND state='ended')`,
		selection.Requested.GetId(), agent, start)
	return err
}
