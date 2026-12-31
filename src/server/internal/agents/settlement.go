package agents

import (
	"context"
	"math"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type settlementTarget struct {
	agentID string
	startID string
	turn    int64
	kind    link.CommandKind
}

// SettleCommand applies an outcome to the exact target of the stored command under the machine lock.
func (s *Service) SettleCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	if settlement.Outcome == link.OutcomeRemoved {
		return nil
	}

	machineID, command := settlement.MachineID, settlement.Command
	var target settlementTarget
	var turn uint64
	switch {
	case command.GetStartAgent() != nil:
		target = settlementTarget{agentID: command.GetStartAgent().GetAgentId(), startID: command.GetId(), kind: link.CommandStartAgent}
	case command.GetPrompt() != nil:
		prompt := command.GetPrompt()
		target = settlementTarget{agentID: prompt.GetAgentId(), startID: prompt.GetStartId(), kind: link.CommandPrompt}
		turn = prompt.GetTurn()
	case command.GetCancelTurn() != nil:
		cancel := command.GetCancelTurn()
		target = settlementTarget{agentID: cancel.GetAgentId(), startID: cancel.GetStartId(), kind: link.CommandCancelTurn}
		turn = cancel.GetTurn()
	case command.GetSteer() != nil:
		// A Steer's target keeps the number of its message in the turn field.
		steer := command.GetSteer()
		target = settlementTarget{agentID: steer.GetAgentId(), startID: steer.GetStartId(), kind: link.CommandSteer}
		turn = steer.GetItem()
	case command.GetStopAgent() != nil:
		stop := command.GetStopAgent()
		if err := s.settleChangeStop(ctx, tx, settlement, stop.GetAgentId(), stop.GetStartId()); err != nil {
			return err
		}
		if err := settleIdleStop(ctx, tx, settlement, stop.GetAgentId()); err != nil {
			return err
		}
		if stop.HarnessUpdate && settlement.Outcome == link.OutcomeFailed {
			return s.refuseHarnessRestart(ctx, tx, machineID, stop.AgentId, stop.StartId, command.Id)
		}
		return s.retireStopCommand(ctx, tx, machineID, stop.GetAgentId(), stop.GetStartId(), command.GetId())
	default:
		return nil
	}
	if target.kind != link.CommandStartAgent && (turn == 0 || turn > math.MaxInt64) {
		return nil
	}
	target.turn = int64(turn)
	if settlement.DeferForAgentStarts {
		return saveDeferredSettlement(ctx, tx, machineID, command.GetId(), target, settlement.Outcome)
	}
	if settlement.Outcome == link.OutcomeHistoryRestored {
		return nil
	}
	return s.applySettlement(ctx, tx, machineID, target, settlement.Outcome, false)
}

func (s *Service) applySettlement(ctx context.Context, tx *store.Tx, machineID string, target settlementTarget, outcome link.SettlementOutcome, cutoff bool) error {
	if target.kind != link.CommandCancelTurn && promptNotDelivered(outcome) {
		if paused, err := PauseStopping(ctx, tx, machineID, target.agentID, target.startID); err != nil {
			return err
		} else if paused {
			// The pending stop will settle the writer. Leave an unread prompt or
			// steer for its successor, and retain the assignment of a paused start.
			if target.kind == link.CommandPrompt || target.kind == link.CommandSteer {
				return nil
			}
			if target.kind == link.CommandStartAgent {
				outcome = link.OutcomeExpired
			}
		}
	}
	if target.kind == link.CommandSteer {
		return s.settleSteer(ctx, tx, machineID, target, outcome, cutoff)
	}
	lead, err := readLeadForReport(ctx, tx, machineID, target.agentID, target.startID)
	if err != nil || lead == nil || lead.final() {
		return err
	}
	if target.kind == link.CommandStartAgent {
		if lead.state != "starting" || lead.runID != nil {
			return nil
		}
		reason := unsettledStartReason(outcome)
		if cutoff && (outcome == link.OutcomeDone || outcome == link.OutcomeHistoryRestored) {
			reason = "history_restored"
		}
		if reason == "" {
			return nil
		}
		if outcome == link.OutcomeFailed && lead.holdsFolder && !cutoff {
			// A placement can change after enqueue. Retry only when the
			// first dispatch was refused before the command left the server.
			var refused bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM link_commands WHERE id=$1 AND policy_refused AND attempt=1 AND NOT dispatched)`, target.startID).Scan(&refused); err != nil {
				return err
			}
			if refused {
				if restored, err := s.undoIdleWake(ctx, tx, target.agentID, target.startID); err != nil || restored {
					return err
				}
			}
			// The server itself refuses to send a start whose sign-in is being checked again.
			if overtaken, err := s.stopOvertakenRenewal(ctx, tx, machineID, target.agentID, target.startID); err != nil || overtaken {
				return err
			}
		}
		return s.failSettledLead(ctx, tx, machineID, target, reason, lead.holdsFolder, cutoff)
	}
	if lead.activeTurn == nil || *lead.activeTurn != target.turn {
		if target.kind == link.CommandPrompt && promptNotDelivered(outcome) {
			// A cancellation can close the turn of a Prompt before its first write, and the Prompt
			// fails afterwards. Its message is still not delivered; the note and the next turn stay
			// with the cancellation's end (finding M1 of the review of w9-paired).
			return settleClosedDirectPrompt(ctx, tx, target)
		}
		return nil
	}
	switch target.kind {
	case link.CommandPrompt:
		switch {
		case promptNotDelivered(outcome):
			_, waited, err := giveUpMessage(ctx, tx, target.agentID, target.startID, target.turn, false, undeliveredRefused)
			if err != nil {
				return err
			}
			if !waited {
				// A Prompt to an idle agent has no waiting row: its message reads as not delivered
				// beside the note, so that a late receipt does not mark it as begun.
				if err := settleOwnTurnMessage(ctx, tx, target.agentID, target.startID, target.turn, "not_delivered", undeliveredRefused); err != nil {
					return err
				}
			}
			if err := appendSettlementNote(ctx, tx, target.agentID, target.turn,
				webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED); err != nil {
				return err
			}
			return s.continueAfterTurn(ctx, tx, target.agentID, target.startID, target.turn, lead.holdsFolder)
		case outcome == link.OutcomeTimedOut:
			return s.failSettledLead(ctx, tx, machineID, target, "machine_did_not_answer", lead.holdsFolder, cutoff)
		case outcome == link.OutcomeHistoryRestored:
			return appendSettlementNote(ctx, tx, target.agentID, target.turn,
				webv1.ThreadNoteKind_THREAD_NOTE_KIND_HISTORY_RESTORED)
		}
	case link.CommandCancelTurn:
		switch outcome {
		case link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported, link.OutcomeTimedOut:
			return appendSettlementNote(ctx, tx, target.agentID, target.turn,
				webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED)
		case link.OutcomeHistoryRestored:
			return appendSettlementNote(ctx, tx, target.agentID, target.turn,
				webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED)
		}
	}
	return nil
}

// promptNotDelivered reports whether a Prompt's outcome says that its message did not reach the agent.
func promptNotDelivered(outcome link.SettlementOutcome) bool {
	return outcome == link.OutcomeFailed || outcome == link.OutcomeExpired || outcome == link.OutcomeUnsupported
}

// settleClosedDirectPrompt marks the message of a Prompt that did not reach the agent as not
// delivered after its turn was closed. Only a direct Prompt's message with no waiting row changes:
// a waiting message keeps its row and the rules of its sends, and settleOwnTurnMessage changes only an
// unresolved message of the Prompt's start, so a settled message never changes.
func settleClosedDirectPrompt(ctx context.Context, tx *store.Tx, target settlementTarget) error {
	var waiting bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2)`,
		target.agentID, target.turn).Scan(&waiting); err != nil || waiting {
		return err
	}
	return settleOwnTurnMessage(ctx, tx, target.agentID, target.startID, target.turn, "not_delivered", undeliveredRefused)
}

func unsettledStartReason(outcome link.SettlementOutcome) string {
	switch outcome {
	case link.OutcomeDone, link.OutcomeFailed:
		return "other"
	case link.OutcomeExpired, link.OutcomeUnsupported:
		return "start_not_delivered"
	case link.OutcomeInterrupted:
		return "start_interrupted"
	case link.OutcomeTimedOut:
		return "start_timed_out"
	}
	return ""
}

func (s *Service) failSettledLead(ctx context.Context, tx *store.Tx, machineID string, target settlementTarget, reason string, held, cutoff bool) error {
	if err := s.failHeldLead(ctx, tx, machineID, target.agentID, target.startID, reason,
		target.kind == link.CommandStartAgent, held, max(1, target.turn), ""); err != nil || !held || cutoff || s.commands == nil {
		return err
	}
	// At a repair cutoff the inventory callback queues stops after all effects are applied.
	intent, err := readStopIntent(ctx, tx, machineID, target.agentID, target.startID)
	if err != nil || intent == nil || intent.commandID != nil {
		return err
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if err != nil || machine.Approval != machines.ApprovalApproved {
		return err
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machineID})
	if err != nil || !presence[machineID].Held {
		return err
	}
	return s.queueStopAttempt(ctx, tx, machineID, stopTarget{AgentID: target.agentID, StartID: target.startID})
}

func (s *Service) failHeldLead(ctx context.Context, tx *store.Tx, machineID, agentID, startID, reason string, beforeStart, held bool, turn int64, message string) error {
	c, err := readModeState(ctx, tx, agentID)
	if err != nil {
		return err
	}
	if c.changing() && c.replacement {
		// The start of a change stops, and its release fails the change (rule 6).
		return s.stopForChange(ctx, tx, machineID, agentID, startID, c)
	}
	if err := s.finishLeadState(ctx, tx, agentID, "failed", reason, beforeStart, held, turn,
		webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, message); err != nil || !held {
		return err
	}
	requestedAt, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	return s.putStopIntent(ctx, tx, machineID, agentID, startID, false, nil, requestedAt)
}

func appendSettlementNote(ctx context.Context, tx *store.Tx, agentID string, turn int64, note webv1.ThreadNoteKind) error {
	var recorded bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'note' AND note_kind = $3
)`, agentID, turn, int32(note)).Scan(&recorded)
	if err != nil || recorded {
		return err
	}
	return appendLeadNote(ctx, tx, agentID, turn, note, link.UseFeedRefresh(ctx))
}
