package agents

import (
	"context"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The hold of an out-of-usage account (issue 134). The owner ruled on 2026-11-25 that when one
// agent hits a usage limit, the idle agents on the same account pause too. Once the account of an
// agent's start is known to be out of usage until a reset, a message to the idle agent waits in
// its queue instead of beginning a turn: the owner's message in the queue of waiting messages, a
// notice or a wake in the queue of notices. A turn that ends while the account is out begins no
// next turn from the queue. The agent sweep sends the first waiting message once the reset has
// passed, and the queue of notices follows as it does after any turn.

// OutOfUsageFunc reports whether the account that an agent's start was bound to is out of usage
// now, for the agent's model. The app wires the Usage part in, so that this package does not
// import it.
type OutOfUsageFunc func(ctx context.Context, q machines.Querier, startID, modelID string) (bool, error)

// outOfUsageReaders holds the reader of each service, beside the Service type of the part's shared
// file, as startGits does.
var outOfUsageReaders sync.Map // *Service → OutOfUsageFunc

// SetOutOfUsage installs the reader of an exhausted account before the service starts serving.
// Without it nothing waits for usage.
func (s *Service) SetOutOfUsage(read OutOfUsageFunc) { outOfUsageReaders.Store(s, read) }

// accountOutOfUsage reports whether the account of the agent's current start is out of usage now.
func (s *Service) accountOutOfUsage(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	read, ok := outOfUsageReaders.Load(s)
	if !ok {
		return false, nil
	}
	var startID *string
	var modelID string
	err := tx.QueryRow(ctx, "SELECT start_id, coalesce(model_id, '') FROM agents WHERE id = $1", agentID).Scan(&startID, &modelID)
	if err != nil || startID == nil {
		return false, err
	}
	return read.(OutOfUsageFunc)(ctx, tx, *startID, modelID)
}

// idleOutOfUsage reports whether the agent is idle and its account is out of usage, so that a
// message to it waits.
func (s *Service) idleOutOfUsage(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	var idle bool
	err := tx.QueryRow(ctx, `
SELECT state = 'idle' AND active_turn IS NULL AND start_id IS NOT NULL FROM agents WHERE id = $1`, agentID).Scan(&idle)
	if err != nil || !idle {
		return false, err
	}
	return s.accountOutOfUsage(ctx, tx, agentID)
}

// usageWaitingAgents holds for an idle agent, aliased a, that the owner does not hold and that
// has a message of its current start that waits and was not sent.
var usageWaitingAgents = `a.state = 'idle' AND a.active_turn IS NULL AND a.control = ` +
	strconv.Itoa(int(controlAgent)) + `
    AND EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id AND w.start_id = a.start_id AND NOT w.dispatched)`

// releaseUsageHolds sends the first waiting message of each idle agent of the machine whose
// account is no longer out of usage, as a turn of its own. An agent of a run that the machine
// announced before the run of its current stream waits for the inventory. The caller's write holds
// the machine's lock, and the machine can receive commands.
func (s *Service) releaseUsageHolds(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
SELECT a.id, a.start_id FROM agents a
WHERE a.machine_id = $1 AND `+usageWaitingAgents+`
    AND NOT EXISTS (
        SELECT FROM link_runs r JOIN link_machines m ON m.machine_id = r.machine_id
        WHERE r.machine_id = a.machine_id AND r.run_id = a.run_id AND a.run_id IS DISTINCT FROM m.admitted_run_id)
ORDER BY a.id`, machineID)
	if err != nil {
		return err
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
	if err != nil {
		return err
	}
	for _, agent := range waiting {
		if _, err := s.promptWaitingMessage(ctx, tx, agent.AgentID, agent.StartID, 0); err != nil {
			return err
		}
	}
	return nil
}
