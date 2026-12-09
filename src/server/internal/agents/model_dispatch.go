package agents

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CheckCommandModel runs under the outbox's machine lock immediately before transport.
func (s *Service) CheckCommandModel(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command) (bool, error) {
	if s.modelPolicy == nil {
		return true, nil
	}
	if start := command.GetStartAgent(); start != nil {
		err := s.modelPolicy.ValidateLaunch(ctx, tx, machine, command.Id, start)
		if errors.Is(err, modelpolicy.ErrAssignment) {
			return false, nil
		}
		return err == nil, err
	}
	var agent, start string
	var item uint64
	if p := command.GetPrompt(); p != nil {
		agent, start, item = p.AgentId, p.StartId, p.Turn
	}
	if p := command.GetSteer(); p != nil {
		agent, start, item = p.AgentId, p.StartId, p.Item
	}
	if c := command.GetSetChoices(); c != nil {
		selection, err := s.modelPolicy.Selection(ctx, tx, c.AgentId, "")
		if err != nil {
			return false, err
		}
		return selection == nil, nil
	}
	if agent == "" {
		return true, nil
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agent, start)
	if err != nil {
		return false, err
	}
	if selection == nil {
		return true, nil
	}
	// Owner messages carry their authority in the stored origin, without a model binding.
	// Match the exact recipient, start and item so agent messages keep their checks.
	var owner bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND start_id=$2 AND number=$3
    AND kind='user' AND origin='owner')`, agent, start, item).Scan(&owner); err != nil {
		return false, err
	}
	if owner {
		return true, nil
	}
	if err := modelpolicy.CheckClient(ctx, tx, machine, false); err != nil {
		return false, nil
	}
	b, err := s.modelPolicy.MessageBinding(ctx, tx, agent, item)
	if err == nil && b.ActiveLaunchId != start {
		err = modelpolicy.ErrAssignment
	}
	if err == nil {
		_, err = s.modelPolicy.ValidateContinuation(ctx, tx, b)
	}
	if errors.Is(err, modelpolicy.ErrAssignment) {
		var post *string
		if err = tx.QueryRow(ctx, `SELECT post_id FROM thread_items WHERE agent_id=$1 AND number=$2`, agent, item).Scan(&post); err != nil {
			return false, err
		}
		if post != nil {
			if _, err = s.modelPolicy.ValidateWake(ctx, tx, *post, agent); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	return err == nil, err
}
