package modelpolicy

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func (s *Service) StoreMessageBinding(ctx context.Context, tx *store.Tx, agent string, item uint64, b *v1.ModelContinuationBinding, v *v1.ModelContinuationValidation) error {
	if b == nil || b.RecipientAgentId != agent {
		return ErrAssignment
	}
	data, err := proto.Marshal(b)
	if err != nil {
		return err
	}
	validation, err := proto.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_message_bindings(agent_id,item_number,binding,validation,resolution_id) VALUES($1,$2,$3,$4,$5)`, agent, item, data, validation, b.AssignmentResolutionId)
	return err
}
func (s *Service) MessageBinding(ctx context.Context, q Querier, agent string, item uint64) (*v1.ModelContinuationBinding, error) {
	var data []byte
	err := q.QueryRow(ctx, `SELECT binding FROM model_policy_message_bindings WHERE agent_id=$1 AND item_number=$2`, agent, item).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrAssignment
	}
	if err != nil {
		return nil, err
	}
	b := &v1.ModelContinuationBinding{}
	err = proto.Unmarshal(data, b)
	return b, err
}
func (s *Service) SaveWake(ctx context.Context, tx *store.Tx, post, agent string, b *v1.ModelContinuationBinding) (*v1.ModelWakeOutcome, error) {
	out := &v1.ModelWakeOutcome{PostId: post, Binding: proto.CloneOf(b)}
	if b == nil || b.RecipientAgentId != agent {
		out.Refusal = v1.ModelRejectionCode_MODEL_REJECTION_CODE_STALE_BINDING
	} else {
		v, err := s.validateContinuation(ctx, tx, b)
		if err == errVerificationPending {
			// A retained binding without a validation stays in the notice queue.
		} else if err == errAccountUnavailable {
			out.Refusal = v1.ModelRejectionCode_MODEL_REJECTION_CODE_ACCOUNT_BLOCKED
		} else if errors.Is(err, ErrAssignment) {
			out.Refusal = v1.ModelRejectionCode_MODEL_REJECTION_CODE_STALE_BINDING
		} else if err != nil {
			return nil, err
		} else {
			out.Validation = v
		}
	}
	return out, storeWake(ctx, tx, post, agent, out)
}

func storeWake(ctx context.Context, tx *store.Tx, post, agent string, out *v1.ModelWakeOutcome) error {
	data, err := proto.Marshal(out)
	if err != nil {
		return err
	}
	var binding []byte
	if out.Binding != nil {
		binding, err = proto.Marshal(out.Binding)
		if err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO model_policy_wakes(post_id,agent_id,binding,outcome) VALUES($1,$2,$3,$4) ON CONFLICT(post_id,agent_id) DO UPDATE SET binding=excluded.binding,outcome=excluded.outcome WHERE model_policy_wakes.outcome IS DISTINCT FROM excluded.outcome`, post, agent, binding, data)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	var project string
	if err = tx.QueryRow(ctx, "SELECT project_id FROM posts WHERE id=$1", post).Scan(&project); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "posts", Scope: project, Key: post, Change: store.Saved})
}

// StoredWake reports the decision to queue a post. Delivery requires ValidateWake.
func (s *Service) StoredWake(ctx context.Context, tx *store.Tx, post, agent string) (*v1.ModelWakeOutcome, error) {
	var data []byte
	err := tx.QueryRow(ctx, `SELECT outcome FROM model_policy_wakes WHERE post_id=$1 AND agent_id=$2`, post, agent).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.SaveWake(ctx, tx, post, agent, nil)
	}
	if err != nil {
		return nil, err
	}
	out := &v1.ModelWakeOutcome{}
	if err = proto.Unmarshal(data, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) ValidateWake(ctx context.Context, tx *store.Tx, post, agent string) (*v1.ModelWakeOutcome, error) {
	out, err := s.StoredWake(ctx, tx, post, agent)
	if err != nil || out.Refusal != 0 {
		return out, err
	}
	return s.SaveWake(ctx, tx, post, agent, out.Binding)
}
func (s *Service) WakeOutcomes(ctx context.Context, q Querier, post string) ([]*v1.ModelWakeOutcome, error) {
	rows, err := q.Query(ctx, `SELECT outcome FROM model_policy_wakes WHERE post_id=$1 ORDER BY agent_id`, post)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*v1.ModelWakeOutcome, error) {
		var data []byte
		if err := row.Scan(&data); err != nil {
			return nil, err
		}
		o := &v1.ModelWakeOutcome{}
		err := proto.Unmarshal(data, o)
		return o, err
	})
}

func (s *Service) SavePostAuthor(ctx context.Context, tx *store.Tx, post, author string, b *v1.ModelContinuationBinding) error {
	if b == nil {
		var err error
		b, err = s.Binding(ctx, tx, author)
		if err != nil && !errors.Is(err, ErrAssignment) {
			return err
		}
	}
	var data []byte
	if b != nil && b.RecipientAgentId == author {
		if _, err := s.ValidateContinuation(ctx, tx, b); err != nil && !errors.Is(err, ErrAssignment) {
			return err
		} else if err == nil {
			data, err = proto.Marshal(b)
			if err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO model_policy_post_authors(post_id,binding) VALUES($1,$2)`, post, data)
	return err
}
func (s *Service) PostAuthor(ctx context.Context, q Querier, post string) (*v1.ModelContinuationBinding, error) {
	var data []byte
	err := q.QueryRow(ctx, `SELECT binding FROM model_policy_post_authors WHERE post_id=$1`, post).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && len(data) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b := &v1.ModelContinuationBinding{}
	err = proto.Unmarshal(data, b)
	return b, err
}

// RefuseWake records a terminal delivery failure without starting another
// conversation. Ungoverned installations have no model decision to change.
func RefuseWake(ctx context.Context, tx *store.Tx, post, agent string) error {
	var data []byte
	err := tx.QueryRow(ctx, "SELECT outcome FROM model_policy_wakes WHERE post_id=$1 AND agent_id=$2", post, agent).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	out := &v1.ModelWakeOutcome{}
	if err = proto.Unmarshal(data, out); err != nil || out.Refusal != 0 {
		return err
	}
	out.Refusal = v1.ModelRejectionCode_MODEL_REJECTION_CODE_MODEL_UNAVAILABLE
	return storeWake(ctx, tx, post, agent, out)
}
