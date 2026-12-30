package agents

import (
	"context"
	"math"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CompactAgent compacts the conversation of an idle agent by hand. One keyed write stores the note
// "Compaction requested.", which begins a turn, and the command Compact for that turn, and the agent
// works. The machine and the agent are checked as for SendMessage, and a working agent is refused.
func (s *Service) CompactAgent(ctx context.Context, req *connect.Request[webv1.CompactAgentRequest]) (*connect.Response[webv1.CompactAgentResponse], error) {
	agentID := req.Msg.GetAgentId()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	response := new(webv1.CompactAgentResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceCompactAgentProcedure, agentID, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			turn, err := s.compactAgent(ctx, tx, machine.ID, lead)
			response.Turn = turn
			return err
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) compactAgent(ctx context.Context, tx *store.Tx, machineID string, lead actionLead) (uint64, error) {
	if lead.final() {
		return 0, errActionEnded
	}
	if lead.startID != nil {
		intent, err := readStopIntent(ctx, tx, machineID, lead.agentID, *lead.startID)
		if err != nil {
			return 0, err
		}
		if intent != nil && !intent.unknownStart && intent.ownerRequestedBy != nil {
			return 0, errActionStopping
		}
	}
	if changing, err := modeChangeRuns(ctx, tx, lead.agentID); err != nil {
		return 0, err
	} else if changing {
		return 0, errModeChanging
	}
	if held, err := s.idleOutOfUsage(ctx, tx, lead.agentID); err != nil {
		return 0, err
	} else if held {
		return 0, errUsageHeld
	}
	if step, err := idleReleaseOf(ctx, tx, lead.agentID); err != nil {
		return 0, err
	} else if step != "" {
		// The compaction opens its turn when the agent has its process again.
		return 0, s.wakeFor(ctx, tx, machineID, lead.agentID, idleNextCompact)
	}
	if lead.state == "starting" {
		return 0, errActionStarting
	}
	if lead.activeTurn != nil {
		return 0, errActionAnswering
	}
	if lead.startID == nil {
		return 0, errActionInternal
	}
	var turn, revision int64
	err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, last_turn = last_item_number + 1,
    active_turn = last_item_number + 1, state = 'working', thread_revision = thread_revision + 1,
    chat_idle_since = NULL, state_thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_turn, thread_revision`, lead.agentID).Scan(&turn, &revision)
	if err != nil {
		return 0, err
	}
	// The note begins the turn, as a message's user item does.
	if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, note_kind)
VALUES ($1, $2, $2, transaction_timestamp(), $3, 'note', $4)`,
		lead.agentID, turn, revision, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_REQUESTED)); err != nil {
		return 0, err
	}
	if err := recordThreadItemChange(ctx, tx, lead.agentID, turn, revision); err != nil {
		return 0, err
	}
	if _, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{AgentId: lead.agentID, StartId: *lead.startID, Turn: uint64(turn)}},
	}, s.limits.Turn); err != nil {
		return 0, err
	}
	if err := s.openedTurn(ctx, tx, lead.agentID, *lead.startID, turn); err != nil {
		return 0, err
	}
	return uint64(turn), recordLeadReference(tx, false, "agents", "", lead.agentID)
}

// SettleCompact applies the outcome of the command Compact under the machine lock. Compact follows
// the rules of Prompt, except that a command that did not reach the harness, or that its harness
// cannot run, ends the turn with the note that the compaction failed, and the agent becomes idle.
func (s *Service) SettleCompact(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	command := settlement.Command.GetCompact()
	if command == nil || settlement.Outcome == link.OutcomeRemoved || command.GetTurn() == 0 || command.GetTurn() > math.MaxInt64 {
		return nil
	}
	target := settlementTarget{agentID: command.GetAgentId(), startID: command.GetStartId(), turn: int64(command.GetTurn()), kind: link.CommandPrompt}
	if settlement.DeferForAgentStarts {
		// A deferred outcome is applied later by the rules of Prompt.
		return saveDeferredSettlement(ctx, tx, settlement.MachineID, settlement.Command.GetId(), target, settlement.Outcome)
	}
	switch settlement.Outcome {
	case link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported:
		lead, err := readLeadForReport(ctx, tx, settlement.MachineID, target.agentID, target.startID)
		if err != nil || lead == nil || lead.final() {
			return err
		}
		const failed = webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_FAILED
		if lead.activeTurn == nil || *lead.activeTurn != target.turn {
			// A terminal prompt can open before the keeper admits Compact. Its turn
			// continues, and the refused command still settles its own request.
			if lead.lastTurn <= target.turn {
				return nil
			}
			var terminalFollowed bool
			err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT FROM thread_items WHERE agent_id = $1 AND start_id = $2
        AND number > $3 AND terminal_turn_id IS NOT NULL
)`, target.agentID, target.startID, target.turn).Scan(&terminalFollowed)
			if err != nil || !terminalFollowed {
				return err
			}
			return appendSettlementNote(ctx, tx, target.agentID, target.turn, failed)
		}
		if err := s.finishLeadState(ctx, tx, target.agentID, "idle", "", false, lead.holdsFolder, target.turn,
			failed, ""); err != nil {
			return err
		}
		return s.SendHeldChoices(ctx, tx, settlement.MachineID, target.agentID)
	case link.OutcomeHistoryRestored:
		return nil
	}
	return s.applySettlement(ctx, tx, settlement.MachineID, target, settlement.Outcome, false)
}
