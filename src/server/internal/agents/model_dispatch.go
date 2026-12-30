package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// CheckCommandModel runs under the outbox's machine lock immediately before transport.
func (s *Service) CheckCommandModel(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command) (bool, error) {
	// A command can wait in the outbox across a pause or a reconnect. The
	// machine lock orders the last check with the pause and the ensuing stop.
	var recipient string
	switch {
	case command.GetStartAgent() != nil:
		recipient = command.GetStartAgent().GetAgentId()
	case command.GetPrompt() != nil:
		recipient = command.GetPrompt().GetAgentId()
	case command.GetSteer() != nil:
		recipient = command.GetSteer().GetAgentId()
	case command.GetCompact() != nil:
		recipient = command.GetCompact().GetAgentId()
	}
	if recipient != "" {
		if waits, err := awaitingPause(ctx, tx, recipient); err != nil || waits {
			return false, err
		}
	}
	if s.modelPolicy == nil && s.WorkerBoard == nil && s.Closings == nil {
		return true, nil
	}
	if start := command.GetStartAgent(); start != nil {
		if s.modelPolicy == nil {
			return true, nil
		}
		if start.OwnerAccountRevision != 0 {
			return s.checkOwnerLaunch(ctx, tx, machine, command.Id, start)
		}
		err := s.modelPolicy.ValidateLaunch(ctx, tx, machine, command.Id, start)
		if errors.Is(err, modelpolicy.ErrAssignment) {
			if !errors.Is(err, modelpolicy.ErrPlacementPending) {
				// A refusal at first dispatch is definitive only before the
				// command leaves the server. A replay must still reconcile.
				var previous string
				e := tx.QueryRow(ctx, `SELECT a.idle_previous_start FROM agents a
 JOIN link_commands c ON c.id=a.start_id WHERE a.id=$1 AND c.id=$2 AND c.attempt=1
 AND NOT c.dispatched AND a.idle_release='waking'`, start.AgentId, command.Id).Scan(&previous)
				if e == nil {
					if restored, e := s.undoIdleWake(ctx, tx, start.AgentId, command.Id); e != nil {
						return false, e
					} else if restored {
						return false, s.failWake(ctx, tx, start.AgentId, previous, err)
					}
				} else if !errors.Is(e, pgx.ErrNoRows) {
					return false, e
				}
			}
			return false, s.modelPolicy.CancelUndispatchedStart(ctx, tx, start.AgentId, command.Id)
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
	if c := command.GetSetChoices(); c != nil && s.modelPolicy != nil {
		selection, err := s.modelPolicy.Selection(ctx, tx, c.AgentId, "")
		if err != nil {
			return false, err
		}
		return selection == nil, nil
	}
	if agent == "" {
		return true, nil
	}
	if s.WorkerBoard != nil {
		ok, err := pendingItem(ctx, tx, agent, item)
		if err != nil || !ok {
			return false, err
		}
	}
	if allowed, asked, err := s.closingRequestAllowed(ctx, tx, machine, agent, start, item); err != nil || asked {
		return allowed, err
	}
	if s.modelPolicy == nil {
		return true, nil
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agent, start)
	if err != nil {
		return false, err
	}
	if selection == nil {
		var permitted bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM agents a
   WHERE a.id=$1 AND a.start_id=$2 AND (NOT a.owner_harness_default OR EXISTS (
    SELECT FROM thread_items t WHERE t.agent_id=a.id AND t.start_id=$2 AND t.number=$3 AND t.kind='user' AND t.origin='owner')))`, agent, start, item).Scan(&permitted)
		return permitted, err
	}
	// Owner messages carry their authority in the stored origin, without a model binding.
	// Match the exact recipient, start and item so agent messages keep their checks.
	var owner bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND start_id=$2 AND number=$3
    AND kind='user' AND origin='owner' AND post_id IS NULL)`, agent, start, item).Scan(&owner); err != nil {
		return false, err
	}
	if owner {
		return true, nil
	}
	if err := modelpolicy.CheckRunner(ctx, tx, machine, false); err != nil {
		if !errors.Is(err, modelpolicy.ErrAssignment) {
			return false, err
		}
		return false, nil
	}
	var current *webv1.ModelContinuationBinding
	b, err := s.modelPolicy.MessageBinding(ctx, tx, agent, item)
	if err == nil {
		// The binding can name an earlier start of the assignment, whose process the idle agent gave back.
		current, err = s.modelPolicy.Binding(ctx, tx, agent)
		if err == nil && (current.ActiveLaunchId != start || !modelpolicy.SameAssignment(current, b)) {
			err = modelpolicy.ErrAssignment
		}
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
			out, err := s.modelPolicy.ValidateWake(ctx, tx, *post, agent)
			if err != nil {
				return false, err
			}
			if out.Refusal == 0 && out.Validation == nil && current.GetActiveLaunchId() == start && modelpolicy.SameAssignment(current, b) && modelpolicy.SameAssignment(b, out.Binding) {
				// A steer already has a waiting row. Return an unsent prompt to
				// the same queue before Link settles the rejected command.
				if command.GetPrompt() != nil {
					return false, s.holdUnverifiedPrompt(ctx, tx, agent, start, int64(item))
				}
				return false, nil
			}
			if out.Refusal != 0 && command.GetPrompt() != nil {
				_, waited, err := giveUpMessage(ctx, tx, agent, start, int64(item), false, undeliveredReplaced)
				if err != nil || waited {
					return false, err
				}
				return false, settleOwnTurnMessage(ctx, tx, agent, start, int64(item), "not_delivered", undeliveredReplaced)
			}
		}
		return false, nil
	}
	return err == nil, err
}

// A queued command can outlive a sign-out, account refresh, or capability change. The start carries
// the account's name of the model. It goes out only while that name still means the owner's choice.
func (s *Service) checkOwnerLaunch(ctx context.Context, tx *store.Tx, machine, command string, start *linkv1.StartAgent) (bool, error) {
	if err := modelpolicy.CheckOwnerOptions(ctx, tx, machine, start.ModelId != nil || start.EffortId != nil); err != nil {
		return false, nil
	}
	var chosen *string
	err := tx.QueryRow(ctx, `SELECT a.owner_model_id
 FROM agents a LEFT JOIN projects p ON p.id=a.project_id
 JOIN sign_ins s ON s.id=a.sign_in_id AND s.harness=a.harness
 WHERE a.id=$1 AND a.start_id=$2 AND a.machine_id=$3 AND a.sign_in_id=$4
 AND a.harness=$5 AND a.sign_in_revision=$6 AND s.document_revision=$6 AND s.enabled
 AND coalesce(a.owner_effort_id,'')=$10
 AND a.owner_harness_default AND a.permission_level=$7 AND a.state='starting'
 AND NOT a.chat_retired AND coalesce(a.chat_id,'')=$8 AND (a.role='global_chat')=$9
 AND ((a.role='lead' AND p.lead_agent_id=a.id)
   OR (a.role IN ('repository_chat','project_chat') AND p.lead_agent_id=a.started_by_agent_id AND NOT p.archived AND NOT p.deleted)
   OR a.role='global_chat')`,
		start.AgentId, command, machine, start.GetSignInId(), start.Harness, start.OwnerAccountRevision, start.PermissionLevel, start.ChatId, start.GlobalChat, start.GetEffortId()).Scan(&chosen)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	description, err := readOwnerHarnessDescription(ctx, tx, machine, start.Harness, start.GetSignInId())
	return err == nil && deref(s.offeredModel(start.Harness, description, chosen)) == start.GetModelId() && supportsLeadSelection(start.Harness, description, start.GetModelId(), start.GetEffortId()) && selection.LevelsOf(description).Offers(webv1.PermissionLevel(start.PermissionLevel)), err
}

// Never replay a passive post, a superseded question or an old direct
// interrupt through the steer fallback, usage queue or command outbox.
func pendingItem(ctx context.Context, tx *store.Tx, agent string, item uint64) (bool, error) {
	var post *string
	var legacy bool
	err := tx.QueryRow(ctx, `SELECT post_id,coalesce(origin='agent' OR (origin='notice' AND origin_agent_id<>agent_id),false)
 FROM thread_items WHERE agent_id=$1 AND number=$2`, agent, item).Scan(&post, &legacy)
	if err != nil {
		return false, err
	}
	if post == nil {
		return !legacy, nil
	}
	return board.PendingDelivery(ctx, tx, *post, agent)
}

// The outbox still owns this command under the machine lock. It never
// crossed the transport boundary and does not spend a send of the message.
func (s *Service) holdUnverifiedPrompt(ctx context.Context, tx *store.Tx, agent, start string, item int64) error {
	var held bool
	err := tx.QueryRow(ctx, `SELECT holds_folder FROM agents WHERE id=$1 AND start_id=$2 AND active_turn=$3`, agent, start, item).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO agent_waiting_messages(agent_id,item,start_id,dispatched,sends)
 SELECT agent_id,number,start_id,false,0 FROM thread_items
 WHERE agent_id=$1 AND number=$2 AND start_id=$3 AND coalesce(delivery,'sent')='sent'
 ON CONFLICT(agent_id,item) DO UPDATE SET dispatched=false,sends=greatest(0,agent_waiting_messages.sends-1)
 WHERE agent_waiting_messages.start_id=$3 AND agent_waiting_messages.dispatched`, agent, item, start)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return s.finishLeadState(ctx, tx, agent, "idle", "", false, held, item, 0, "")
}
