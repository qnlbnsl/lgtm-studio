package agents

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The hold of an out-of-usage account (issue 134). The owner ruled on 2026-11-25 that when one
// agent hits a usage limit, the idle agents on the same account pause too. Once the account of an
// agent's start is known to be out of usage until a reset, a message to the idle agent waits
// instead of beginning a turn: the owner's message among the waiting messages, marked usage_held,
// and a notice or a wake among the notices, because DeliverMessage refuses it with errUsageHeld,
// which counts as a wait. A turn that ends while the account is out begins no next turn from the
// waiting messages. The agent sweep sends the first waiting message once the reset has passed,
// and the queue of notices follows as it does after any turn.

// errUsageHeld refuses a turn of an idle agent whose account is out of usage. A notice or a wake
// waits on it, and Compact names it.
var errUsageHeld = store.NewDomainError("The agent's account is out of usage until its reset.")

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

// queueUsageMessage stores the owner's message to an idle agent whose account is out of usage as
// a waiting message of its own turn, which the release at the reset begins. At most
// maxWaitingMessages wait.
func queueUsageMessage(ctx context.Context, tx *store.Tx, lead actionLead, origin MessageOrigin, text string) (DeliveredMessage, error) {
	var waiting int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1", lead.agentID).Scan(&waiting); err != nil {
		return DeliveredMessage{}, err
	}
	if waiting >= maxWaitingMessages {
		return DeliveredMessage{}, errActionMessagesWaiting
	}
	var item, revision int64
	if err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_item_number, thread_revision`, lead.agentID).Scan(&item, &revision); err != nil {
		return DeliveredMessage{}, err
	}
	if err := insertMessageItem(ctx, tx, lead.agentID, *lead.startID, item, item, revision, origin, text); err != nil {
		return DeliveredMessage{}, err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_messages (agent_id, item, start_id, usage_held) VALUES ($1, $2, $3, true)`,
		lead.agentID, item, *lead.startID)
	return DeliveredMessage{Turn: uint64(item), Item: uint64(item)}, err
}

// usageWaitingAgents holds for an idle agent, aliased a, whose run mode does not change and that
// has a message of its current start that waits and was not sent.
const usageWaitingAgents = `a.state = 'idle' AND a.active_turn IS NULL AND a.handoff_mode IS NULL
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
