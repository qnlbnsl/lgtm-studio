package modelpolicy

import (
	"context"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func (s *Service) pendingGeneration(ctx context.Context, tx *store.Tx, project, repository, machine, path, prompt string) (*linkv1.MachineCall, *v1.ModelResolution, error) {
	// Review batches claim their evidence once and keep no replayable prompt.
	if path == "" {
		return nil, nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT g.request,r.resolution FROM model_policy_generations g JOIN model_policy_resolutions r ON r.id=g.resolution_id JOIN model_policy_attempts a ON a.resolution_id=r.id WHERE g.machine_id=$1 AND NOT g.blocked AND a.state IN ('prepared','uncertain') ORDER BY r.recorded_at DESC,r.id DESC`, machine)
	if err != nil {
		return nil, nil, err
	}
	type pending struct {
		call *linkv1.MachineCall
		r    *v1.ModelResolution
	}
	pendingCalls, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pending, error) {
		var a, b []byte
		p := pending{call: &linkv1.MachineCall{}, r: &v1.ModelResolution{}}
		if err := row.Scan(&a, &b); err != nil {
			return p, err
		}
		if err := proto.Unmarshal(a, p.call); err != nil {
			return p, err
		}
		err := proto.Unmarshal(b, p.r)
		return p, err
	})
	if err != nil {
		return nil, nil, err
	}
	for _, p := range pendingCalls {
		if p.call.CheckoutPath != path || p.call.GetGenerateText().GetPrompt() != prompt || p.r.ProjectId != project || project == "" && p.r.RepositoryId != repository {
			continue
		}
		id, err := store.NewID()
		if err != nil {
			return nil, nil, err
		}
		query := &linkv1.MachineCall{CallId: id, Kind: &linkv1.MachineCall_GenerationOutcome{GenerationOutcome: &linkv1.GenerationOutcome{OriginalCallId: p.call.CallId, OriginalRequest: p.call.GetGenerateText()}}}
		return query, p.r, nil
	}
	return nil, nil, nil
}

func (s *Service) validateGenerationQuery(ctx context.Context, tx *store.Tx, machine string, call *linkv1.MachineCall) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	if err := CheckRunner(ctx, tx, machine, true); err != nil {
		return err
	}
	query := call.GetGenerationOutcome()
	var data []byte
	if err := tx.QueryRow(ctx, `SELECT request FROM model_policy_generations WHERE call_id=$1 AND machine_id=$2`, query.OriginalCallId, machine).Scan(&data); err != nil {
		return ErrAssignment
	}
	original := &linkv1.MachineCall{}
	if err := proto.Unmarshal(data, original); err != nil {
		return err
	}
	if !proto.Equal(original.GetGenerateText(), query.OriginalRequest) {
		return ErrAssignment
	}
	return nil
}

// GenerationFailure reconciles an explicit runner reply. Transport errors stay uncertain.
func (s *Service) GenerationFailure(ctx context.Context, tx *store.Tx, r *v1.ModelResolution, failure *linkv1.CallError, original *linkv1.MachineCall) (*linkv1.MachineCall, *v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, nil, err
	}
	var reason string
	switch failure.GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		reason = noProviderRefusal
	case linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_QUOTA_EXHAUSTED:
		reason = "quota_exhausted"
	case linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_ACCOUNT_BLOCKED:
		reason = "account_blocked"
	case linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN:
		return nil, nil, nil
	default:
		_, err := tx.Exec(ctx, `UPDATE model_policy_attempts SET state='ended',updated_at=transaction_timestamp() WHERE resolution_id=$1 AND state IN ('prepared','uncertain')`, r.Id)
		return nil, nil, err
	}
	if err := s.recordRefusal(ctx, tx, r.Id, reason); err != nil {
		return nil, nil, err
	}
	next, err := s.RetryAttempt(ctx, tx, r.Id)
	if err != nil {
		return nil, nil, err
	}
	if next.Selection == nil {
		return nil, next, nil
	}
	var data []byte
	var machine string
	if err = tx.QueryRow(ctx, `SELECT request,machine_id FROM model_policy_generations WHERE resolution_id=$1`, r.Id).Scan(&data, &machine); err != nil {
		return nil, nil, err
	}
	old := &linkv1.MachineCall{}
	if err = proto.Unmarshal(data, old); err != nil {
		return nil, nil, err
	}
	if old.CheckoutPath == "" {
		if original == nil || original.GetGenerateText() == nil || !proto.Equal(old, generationRecord(original)) {
			return nil, nil, ErrAssignment
		}
		old = original
	}
	return s.generationCall(ctx, tx, next.AssignmentId, machine, old.CheckoutPath, old.GetGenerateText().Prompt, next)
}
