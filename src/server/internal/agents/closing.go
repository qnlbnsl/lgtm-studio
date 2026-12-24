package agents

import (
	"context"
	"errors"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// sessionSettled reports whether the session of an idle agent may close. An agent that owes its
// closing report is asked for it first, in a turn of its own, and the session stays open until the
// report or its exception is saved. The server asks, so every harness and run mode behaves alike.
// The caller holds the lock of the machine.
func (s *Service) sessionSettled(ctx context.Context, tx *store.Tx, machineID, agentID string) (bool, error) {
	if s.Closings == nil {
		return true, nil
	}
	step, err := s.Closings.Next(ctx, tx, agentID)
	if err != nil || step != settings.ClosingDue {
		return step == settings.ClosingSettled, err
	}
	lead := actionLead{agentID: agentID}
	if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1", agentID).
		Scan(&lead.startID, &lead.state, &lead.activeTurn); err != nil {
		return false, err
	}
	if lead.activeTurn != nil {
		return false, nil
	}
	// The request gives no new work, so it needs no assignment. The task of a finished worker is no
	// longer its own. closingRequestAllowed checks the start again before the machine receives it.
	delivered, err := s.deliverValidatedMessage(ctx, tx, machineID, lead,
		MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}, settings.ClosingRequest, nil, false, false)
	switch {
	case errors.Is(err, errActionStopping):
		return true, nil
	case errors.Is(err, errActionStarting), errors.Is(err, errModeChanging):
		return false, nil
	case errors.Is(err, errUsageHeld):
		return false, s.Closings.NotAsked(ctx, tx, agentID, "usage_limit")
	case err != nil:
		return false, err
	}
	return false, s.Closings.Asked(ctx, tx, agentID, int64(delivered.Turn))
}

// retireWorker stops a worker whose work was accepted, after its closing report.
func (s *Service) retireWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) error {
	if settled, err := s.sessionSettled(ctx, tx, machineID, workerID); err != nil || !settled {
		return err
	}
	return s.StopWorker(ctx, tx, machineID, leadID, workerID)
}

// CloseWorker stops a worker for its lead. An idle worker that owes its closing report files it
// first, and RetireCompleted stops it afterwards. A worker in a turn, or with open work, stops now.
func (s *Service) CloseWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) error {
	worker, err := WorkerOf(ctx, tx, leadID, workerID)
	if err != nil {
		return err
	}
	if s.Closings != nil && s.WorkerBoard != nil && worker.State == webv1.AgentState_AGENT_STATE_IDLE {
		owes, err := s.Closings.Owes(ctx, tx, workerID)
		if err != nil {
			return err
		}
		if owes {
			if _, err := s.registry.TryLock(ctx, tx, worker.MachineID); err != nil {
				return err
			}
			if retires, err := s.WorkerBoard.RetireWorker(ctx, tx, workerID); err != nil {
				return err
			} else if retires {
				settled, err := s.sessionSettled(ctx, tx, worker.MachineID, workerID)
				if err != nil || !settled {
					return err
				}
			}
		}
	}
	return s.StopWorker(ctx, tx, machineID, leadID, workerID)
}

// closeLeads asks each lead whose work is done for its closing report. The lead stays idle after it,
// because the owner may still write to it.
func (s *Service) closeLeads(ctx context.Context) error {
	if s.Closings == nil {
		return nil
	}
	return s.WorkerBoard.CloseLeads(ctx, s.Closings.Owes, func(ctx context.Context, tx *store.Tx, machineID, agentID string) error {
		_, err := s.sessionSettled(ctx, tx, machineID, agentID)
		return err
	})
}

// closingTurn reports whether the turn asked for the closing report, and whether it held nothing
// else. A message that joined the turn makes its answer an ordinary one.
func (s *Service) closingTurn(ctx context.Context, tx *store.Tx, agentID string, turn int64) (closing, hidden bool, err error) {
	if s.Closings == nil {
		return false, false, nil
	}
	if closing, err = s.Closings.RequestTurn(ctx, tx, agentID, turn); err != nil || !closing {
		return false, false, err
	}
	err = tx.QueryRow(ctx, `
SELECT NOT EXISTS (SELECT 1 FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'user' AND number <> $2)`, agentID, turn).Scan(&hidden)
	return true, hidden, err
}

// closingRequestAllowed decides about the command of a request for a closing report. asked is false
// for every other message.
func (s *Service) closingRequestAllowed(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, item uint64) (allowed, asked bool, err error) {
	if s.Closings == nil {
		return false, false, nil
	}
	if asked, err = s.Closings.RequestTurn(ctx, tx, agentID, int64(item)); err != nil || !asked {
		return false, false, err
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agentID, startID)
	if err != nil || selection == nil {
		return err == nil, true, err
	}
	if err := modelpolicy.CheckRunner(ctx, tx, machineID, false); err != nil {
		return false, true, nil
	}
	err = s.modelPolicy.VerifiedProcess(ctx, tx, agentID, startID)
	if modelpolicy.Refusal(err) {
		return false, true, nil
	}
	return err == nil, true, err
}

// closingEnded marks the closing report of an agent that stopped or failed before it. An automatic
// resume never repeats a request that the end interrupted. Studio asks again when the resumed
// session closes.
func (s *Service) closingEnded(ctx context.Context, tx *store.Tx, agentID, state string) error {
	if s.Closings == nil {
		return nil
	}
	var resumes bool
	var last int64
	if err := tx.QueryRow(ctx, "SELECT resume_mark IS NOT NULL, last_turn FROM agents WHERE id = $1", agentID).Scan(&resumes, &last); err != nil {
		return err
	}
	if resumes {
		asked, err := s.Closings.RequestTurn(ctx, tx, agentID, last)
		if err != nil {
			return err
		}
		if asked {
			if _, err := tx.Exec(ctx, `
UPDATE agents SET resume_mark = 'without_turn' WHERE id = $1 AND session_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM agent_waiting_messages WHERE agent_id = $1 AND NOT (usage_held AND NOT dispatched))`, agentID); err != nil {
				return err
			}
		}
	}
	return s.Closings.Ended(ctx, tx, agentID, state, resumes)
}
