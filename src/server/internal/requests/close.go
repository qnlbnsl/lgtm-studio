package requests

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// closeWhere closes every open request that the condition selects with the outcome. The condition
// names its arguments from $2, because $1 is the outcome. No command follows, because the runner
// no longer holds such a request.
func (s *Service) closeWhere(ctx context.Context, tx *store.Tx, refresh bool, outcome webv1.RequestOutcome, condition string, args ...any) error {
	rows, err := tx.Query(ctx, `
UPDATE requests SET open = false, outcome = $1, closed_at = transaction_timestamp()
WHERE open AND `+condition+` RETURNING id`, append([]any{int16(outcome)}, args...)...)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := recordRequest(ctx, tx, refresh, id); err != nil {
			return err
		}
	}
	return nil
}

// ApplyRequestClosed closes a request that the adapter withdrew, or that the owner answered in
// the terminal of an interactive agent's program. The terminal's answer closes a permission request
// as allowed or denied by the owner, and no command follows, because the program already has the
// answer. A request that is no longer open stays as it is, so a card's answer that the server
// stored first stands.
func (s *Service) ApplyRequestClosed(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	closed := event.GetRequestClosed()
	if closed == nil || closed.GetRequest() > math.MaxInt64 {
		return nil
	}
	const condition = `machine_id = $2 AND agent_id = $3 AND start_id = $4 AND number = $5 AND run_id = $6`
	args := []any{machineID, closed.GetAgentId(), closed.GetStartId(), int64(closed.GetRequest()), closed.GetRunId()}
	outcome, decision := webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN, webv1.RequestDecision_REQUEST_DECISION_UNSPECIFIED
	switch closed.GetTerminalDecision() {
	case linkv1.RequestDecision_REQUEST_DECISION_ALLOW:
		outcome, decision = webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED, webv1.RequestDecision_REQUEST_DECISION_ALLOW
	case linkv1.RequestDecision_REQUEST_DECISION_DENY:
		outcome, decision = webv1.RequestOutcome_REQUEST_OUTCOME_DENIED, webv1.RequestDecision_REQUEST_DECISION_DENY
	}
	if decision == webv1.RequestDecision_REQUEST_DECISION_UNSPECIFIED {
		return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), outcome, condition, args...)
	}
	answer, err := proto.Marshal(&webv1.RequestAnswer{
		By:         webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER,
		Answer:     &webv1.RequestAnswer_Decision{Decision: decision},
		InTerminal: true,
	})
	if err != nil {
		return err
	}
	var id string
	err = tx.QueryRow(ctx, `
UPDATE requests SET open = false, outcome = $1, closed_at = transaction_timestamp(), answer = $7
WHERE open AND kind = $8 AND `+condition+` RETURNING id`, append(append([]any{int16(outcome)}, args...), answer, permissionKind)...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// A request of another kind has no decision: it closes as withdrawn.
		return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN, condition, args...)
	}
	if err != nil {
		return err
	}
	return recordRequest(ctx, tx, link.UseFeedRefresh(ctx), id)
}

// TurnEnded closes the open requests of the start's turn as "turn ended". The Agents part calls it
// in the write that applies TurnEnded.
func (s *Service) TurnEnded(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64) error {
	return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), webv1.RequestOutcome_REQUEST_OUTCOME_TURN_ENDED,
		// A question of ask_owner outlives the turn that asked it. Stage 2, part 9, sprint I.
		`agent_id = $2 AND start_id = $3 AND turn = $4 AND NOT by_tool`, agentID, startID, turn)
}

// StartEnded closes a start's requests. An ask_owner answer goes to the
// conversation, so its question survives a restart or a change of run mode.
// A permanent end also closes questions from earlier starts of that conversation.
func (s *Service) StartEnded(ctx context.Context, tx *store.Tx, agentID, startID, reason string) error {
	outcome := webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED
	condition := `agent_id = $2 AND start_id = $3`
	switch reason {
	case runnerRestarted:
		outcome = webv1.RequestOutcome_REQUEST_OUTCOME_RUNNER_RESTARTED
		condition += ` AND NOT by_tool`
	case "machine_restarted", "runner_updated", agents.StartEndedForModeChange:
		condition += ` AND NOT (by_tool AND kind = 'question')`
	default:
		condition = `agent_id = $2 AND (start_id = $3 OR (by_tool AND kind = 'question'
    AND EXISTS (SELECT FROM agents WHERE id = $2 AND start_id = $3)))`
	}
	return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), outcome, condition, agentID, startID)
}

// StartAdopted keeps open the requests of a kept start that its keeper still holds, and closes the
// start's other open requests as "runner restarted".
func (s *Service) StartAdopted(ctx context.Context, tx *store.Tx, agentID, startID string, open []uint64) error {
	kept := make([]int64, 0, len(open))
	for _, number := range open {
		if number <= math.MaxInt64 {
			kept = append(kept, int64(number))
		}
	}
	return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), webv1.RequestOutcome_REQUEST_OUTCOME_RUNNER_RESTARTED,
		`agent_id = $2 AND start_id = $3 AND NOT by_tool AND NOT number = ANY($4::bigint[])`, agentID, startID, kept)
}

// RemoveMachine closes the open requests of a removed machine as "agent ended". The Link part
// calls it in the write that removes the machine.
func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED,
		`machine_id = $2`, machineID)
}

// Waiting reports whether the agent has an open request, or a request that closed after since.
// The stall sweep skips a worker that waits, and a worker whose wait for the owner ended within its
// stall: the worker's silence counts from the close, not from its last output before the wait.
func (s *Service) Waiting(ctx context.Context, tx *store.Tx, agentID string, since time.Time) (bool, error) {
	var waiting bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE agent_id = $1 AND (open OR closed_at > $2))`,
		agentID, since).Scan(&waiting)
	return waiting, err
}

// SettleAnswer applies the outcome of the command AnswerRequest. A command that was not done
// leaves its request closed as "not delivered", unless the request closed without an answer. The
// outcome "removed" changes nothing, because the removal of the machine closes its requests.
func (s *Service) SettleAnswer(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	if settlement.Command.GetAnswerRequest() == nil || settlement.Outcome == link.OutcomeDone ||
		settlement.Outcome == link.OutcomeRemoved {
		return nil
	}
	rows, err := tx.Query(ctx, `
UPDATE requests SET outcome = $3
WHERE command_id = $1 AND machine_id = $2 AND NOT open AND answer IS NOT NULL RETURNING id`,
		settlement.Command.GetId(), settlement.MachineID, int16(webv1.RequestOutcome_REQUEST_OUTCOME_NOT_DELIVERED))
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := recordRequest(ctx, tx, link.UseFeedRefresh(ctx), id); err != nil {
			return err
		}
	}
	return nil
}

// AutomaticRefusal checks the most recent permission of this turn. A denial
// that also created a rule can still have come from the owner.
func (s *Service) AutomaticRefusal(ctx context.Context, tx *store.Tx, agent string, turn int64) (bool, error) {
	var outcome webv1.RequestOutcome
	var data []byte
	err := tx.QueryRow(ctx, `SELECT outcome, answer FROM requests
 WHERE agent_id=$1 AND turn=$2 AND kind='permission'
 ORDER BY asked_at DESC, number DESC LIMIT 1`, agent, turn).Scan(&outcome, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || outcome != webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE {
		return outcome == webv1.RequestOutcome_REQUEST_OUTCOME_REFUSED_BY_LEVEL, err
	}
	var answer webv1.RequestAnswer
	if err := proto.Unmarshal(data, &answer); err != nil {
		return false, err
	}
	return answer.By == webv1.RequestAnswerer_REQUEST_ANSWERER_RULE, nil
}

// CloseRecovery withdraws only the outstanding question created by the sweep.
func (s *Service) CloseRecovery(ctx context.Context, tx *store.Tx, id string) error {
	return s.closeWhere(ctx, tx, link.UseFeedRefresh(ctx), webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN, "id=$2 AND by_tool AND kind='question'", id)
}
