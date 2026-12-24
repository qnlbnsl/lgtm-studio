package agents

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// LockChatMachine puts chat writes in the same lock order as Link tool calls.
func (s *Service) LockChatMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	_, err := s.registry.Lock(ctx, tx, machineID)
	return err
}

// StopIdleChat requests a normal stop if a chat has been idle since cutoff or
// earlier. The caller guards promotions. A message or a report can arrive after
// the sweep selected the chat, so check the current start under its machine lock.
func (s *Service) StopIdleChat(ctx context.Context, tx *store.Tx, agentID string, cutoff time.Time) error {
	return s.stopIdleChat(ctx, tx, agentID, cutoff, false)
}

// CloseIdleChat stops an idle chat as StopIdleChat does, after its closing report. A promotion does
// not wait for one, because the new project continues the conversation.
func (s *Service) CloseIdleChat(ctx context.Context, tx *store.Tx, agentID string, cutoff time.Time) error {
	return s.stopIdleChat(ctx, tx, agentID, cutoff, true)
}

func (s *Service) stopIdleChat(ctx context.Context, tx *store.Tx, agentID string, cutoff time.Time, report bool) error {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return nil
	}
	if err != nil {
		return err
	}

	// A long turn may have finished without producing output. Late output, an
	// interactive prompt or a pending request can also outlive a reported turn.
	lead := actionLead{agentID: agentID, state: "idle"}
	var limited bool
	err = tx.QueryRow(ctx, `
SELECT a.start_id, `+usageLimitedTurn+` FROM agents a
WHERE a.id = $1 AND a.machine_id = $2 AND a.chat_id IS NOT NULL AND NOT a.chat_retired
    AND a.role IN ('repository_chat', 'project_chat', 'global_chat')
    AND a.state = 'idle' AND a.active_turn IS NULL AND a.start_id IS NOT NULL AND a.holds_folder
    AND a.chat_idle_since <= $3 AND a.created_at <= $3 AND a.started_at <= $3
    AND (a.last_output_at IS NULL OR a.last_output_at <= $3)
    AND a.handoff_mode IS NULL AND NOT a.writer_closed AND a.sign_in_renewal IS NULL
    AND a.requested_model_id IS NULL AND a.requested_level IS NULL
    AND a.terminal_waiting_since IS NULL AND (a.start_mode <> $4 OR a.terminal_state IN ($5, $6))
    AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.machine_id = a.machine_id
        AND i.agent_id = a.id AND i.start_id = a.start_id)
    AND NOT EXISTS (SELECT FROM agent_waiting_messages q WHERE q.agent_id = a.id)
    AND NOT EXISTS (SELECT FROM agent_waiting_notices n WHERE n.lead_id = a.id)`,
		agentID, machineID, cutoff, modeInteractive, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY,
		linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE).Scan(&lead.startID, &limited)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if limited && s.Closings != nil {
		// A chat that hit the limit in the turn of its closing report has no work to go on with.
		var last int64
		if err := tx.QueryRow(ctx, "SELECT last_turn FROM agents WHERE id = $1", agentID).Scan(&last); err != nil {
			return err
		}
		_, hidden, err := s.closingTurn(ctx, tx, agentID, last)
		if err != nil {
			return err
		}
		limited = !hidden
	}
	if limited {
		// The stall watch has its own retry and stop policy for these turns.
		rules, err := s.readStallRules(ctx, tx)
		if err != nil || rules.on && rules.usageWait > 0 {
			return err
		}
	}
	if waiting, err := s.requestWaiting(ctx, tx, agentID, cutoff); err != nil || waiting {
		return err
	}
	if report {
		if step, err := s.settleSession(ctx, tx, machineID, agentID, true); err != nil || step != closingSettled {
			return err
		}
	}
	return s.stopAgent(ctx, tx, machine, lead)
}
