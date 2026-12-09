package modelpolicy

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// SetAppliedNote installs the conversation writer before the server starts serving.
func (s *Service) SetAppliedNote(write func(context.Context, *store.Tx, *v1.ModelOverrideGrant, *v1.ModelResolution) error) {
	s.appliedNote = write
}
func (s *Service) SaveThreadNote(ctx context.Context, tx *store.Tx, agent string, item uint64, note *v1.ThreadNote) error {
	data, err := proto.Marshal(note)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO model_policy_thread_notes(agent_id,item_number,note) VALUES($1,$2,$3)", agent, item, data)
	return err
}
func (s *Service) ThreadNote(ctx context.Context, q Querier, agent string, item uint64) (*v1.ThreadNote, error) {
	var data []byte
	err := q.QueryRow(ctx, "SELECT note FROM model_policy_thread_notes WHERE agent_id=$1 AND item_number=$2", agent, item).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	note := &v1.ThreadNote{}
	err = proto.Unmarshal(data, note)
	return note, err
}

// FillThreadAuthority projects immutable launch and message authority onto its original item.
func (s *Service) FillThreadAuthority(ctx context.Context, q Querier, agent string, item *v1.ThreadItem) error {
	if item == nil || item.Kind != v1.ThreadItemKind_THREAD_ITEM_KIND_USER {
		return nil
	}
	var data, validation []byte
	err := q.QueryRow(ctx, `SELECT r.resolution,m.validation FROM model_policy_message_bindings m JOIN model_policy_resolutions r ON r.id=m.resolution_id WHERE m.agent_id=$1 AND m.item_number=$2`, agent, item.Number).Scan(&data, &validation)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if len(data) > 0 {
		item.ModelResolution = &v1.ModelResolution{}
		if err := proto.Unmarshal(data, item.ModelResolution); err != nil {
			return err
		}
	} else {
		var start *string
		if err := q.QueryRow(ctx, `SELECT start_id FROM thread_items WHERE agent_id=$1 AND number=$2`, agent, item.Number).Scan(&start); err != nil {
			return err
		}
		if start != nil {
			selection, err := s.Selection(ctx, q, agent, *start)
			if err != nil {
				return err
			}
			if selection != nil {
				item.ModelResolution = selection.Requested
			}
		}
	}
	if len(validation) > 0 {
		item.ContinuationValidation = &v1.ModelContinuationValidation{}
		if err := proto.Unmarshal(validation, item.ContinuationValidation); err != nil {
			return err
		}
	}
	err = q.QueryRow(ctx, `SELECT grant_record FROM model_policy_grants WHERE thread_agent_id=$1 AND user_message_item=$2 ORDER BY id DESC LIMIT 1`, agent, item.Number).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	item.ModelOverrideGrant = &v1.ModelOverrideGrant{}
	return proto.Unmarshal(data, item.ModelOverrideGrant)
}
