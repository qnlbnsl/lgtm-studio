package agents

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The hold of an out-of-usage account (issue 134). The owner ruled on 2026-11-25 that when one
// agent hits a usage limit, the idle agents on the same account pause too.
//
// The hold has one source of truth: the deadline recorded for the agent's bound account. While a
// row of that account exists, its windows decide the deadline, and the agent records it with the
// account's identity. When the row is replaced or missing, the recorded deadline of the same
// account still holds. A start of the agent on the same account, after a restart, a change of run
// mode or a renewal of its credential, keeps the hold; a start on another account does not.
//
// While the account is out of usage, an idle agent takes no new turn: every message to it, the
// owner's, a notice or a wake, joins the agent's queue of waiting messages, marked usage_held, in
// the order of its arrival. Once the deadline has passed, one shared path releases the queue to
// the agent's current start, one turn per message. Send now messages go first, in arrival order,
// followed by the rest of the queue in arrival order. The agent sweep, the end of a turn, or the
// next message to the agent can release the first waiting message. A message is
// never thrown away because a reading of an account is missing. When the account was really
// signed out, the start fails with its own sign-in fault, and its messages take the outcome of a
// failed turn. The queue stays held through a restart of the machine and moves with its files to
// the new start. A start that the owner asked to stop opens none of it, and the idle-team watch
// keeps a team with such a queue open.

// errUsageHeld refuses a turn of an idle agent whose account is out of usage: a probe of the stall
// watch waits on it, and Compact names it.
var errUsageHeld = store.NewDomainError("The agent's account is out of usage until its reset.")

// UsageHoldFunc reports the account that an agent's start was bound to, an empty text for a start
// without one; whether a row of that account exists now; and, while it does, until when the
// account is out of usage for the agent's model, zero when it is not. The app wires the Usage part
// in (usage.StartUsageHold), so that this package does not import it.
type UsageHoldFunc func(ctx context.Context, q machines.Querier, startID, modelID string) (accountID string, until time.Time, present bool, err error)

// usageHoldReaders holds the reader of each service, beside the Service type of the part's shared
// file, as startGits does.
var usageHoldReaders sync.Map // *Service → UsageHoldFunc

// SetUsageHold installs the reader of an exhausted account before the service starts serving.
// Without it nothing waits for usage.
func (s *Service) SetUsageHold(read UsageHoldFunc) { usageHoldReaders.Store(s, read) }

// accountOutOfUsage reports whether the bound account of the agent's current start is out of
// usage now, from the deadline that the agent records for that account.
func (s *Service) accountOutOfUsage(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	read, ok := usageHoldReaders.Load(s)
	if !ok {
		return false, nil
	}
	var startID *string
	var modelID string
	err := tx.QueryRow(ctx, "SELECT start_id, coalesce(model_id, '') FROM agents WHERE id = $1", agentID).Scan(&startID, &modelID)
	if err != nil || startID == nil {
		return false, err
	}
	accountID, until, present, err := read.(UsageHoldFunc)(ctx, tx, *startID, modelID)
	if err != nil || accountID == "" {
		return false, err
	}
	if present {
		// The account's own reading decides, and the agent records it.
		var end *time.Time
		if !until.IsZero() {
			end = &until
		}
		_, err := tx.Exec(ctx, `
UPDATE agents SET usage_hold_account_id = CASE WHEN $3::timestamptz IS NULL THEN NULL ELSE $2 END, usage_hold_until = $3
WHERE id = $1 AND (usage_hold_until IS DISTINCT FROM $3
    OR usage_hold_account_id IS DISTINCT FROM CASE WHEN $3::timestamptz IS NULL THEN NULL ELSE $2 END)`, agentID, accountID, end)
		return end != nil, err
	}
	// No row of the account exists now. Its recorded deadline still holds, and a deadline of
	// another account is forgotten, because the agent's account changed.
	var out bool
	err = tx.QueryRow(ctx, `
WITH cleared AS (
    UPDATE agents SET usage_hold_account_id = NULL, usage_hold_until = NULL
    WHERE id = $1 AND usage_hold_account_id IS DISTINCT FROM $2 AND usage_hold_account_id IS NOT NULL RETURNING id
)
SELECT coalesce(usage_hold_account_id = $2 AND usage_hold_until > clock_timestamp(), false) FROM agents WHERE id = $1`,
		agentID, accountID).Scan(&out)
	return out, err
}

// usageQueue decides whether a new message to the agent joins its queue of an account's reset,
// with one reading of the account's usage. New messages join if the current start has a backlog
// or if the idle agent's account is out of usage. Once usage is back, the queue's first message
// can open its turn.
func (s *Service) usageQueue(ctx context.Context, tx *store.Tx, lead actionLead) (bool, error) {
	var backlog bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND start_id = $2 AND usage_held AND NOT dispatched)`,
		lead.agentID, *lead.startID).Scan(&backlog); err != nil {
		return false, err
	}
	if lead.activeTurn != nil {
		return backlog, nil
	}
	out, err := s.accountOutOfUsage(ctx, tx, lead.agentID)
	if err != nil || out || !backlog {
		return out || backlog, err
	}
	_, err = s.releaseWaiting(ctx, tx, lead.agentID, *lead.startID, 0, true)
	return true, err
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
	return queueUnsentMessage(ctx, tx, lead, origin, text, true)
}

// queueUnsentMessage stores a message that begins a turn of its own later. usageHeld says that it waits for
// the reset of the agent's account, and not only for the agent's process.
func queueUnsentMessage(ctx context.Context, tx *store.Tx, lead actionLead, origin MessageOrigin, text string, usageHeld bool) (DeliveredMessage, error) {
	var waiting int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1", lead.agentID).Scan(&waiting); err != nil {
		return DeliveredMessage{}, err
	}
	if waiting >= maxWaitingMessages {
		return DeliveredMessage{}, errActionMessagesWaiting
	}
	var item, revision int64
	var idle bool
	if err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1,
    state_thread_revision = CASE WHEN state = 'idle' AND active_turn IS NULL THEN thread_revision + 1 ELSE state_thread_revision END
WHERE id = $1 RETURNING last_item_number, thread_revision, state = 'idle' AND active_turn IS NULL`, lead.agentID).Scan(&item, &revision, &idle); err != nil {
		return DeliveredMessage{}, err
	}
	if err := insertMessageItem(ctx, tx, lead.agentID, *lead.startID, item, item, revision, origin, text); err != nil {
		return DeliveredMessage{}, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_messages (agent_id, item, start_id, usage_held, unsent) VALUES ($1, $2, $3, $4, true)`,
		lead.agentID, item, *lead.startID, usageHeld); err != nil {
		return DeliveredMessage{}, err
	}
	if idle {
		if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", lead.agentID); err != nil {
			return DeliveredMessage{}, err
		}
	}
	return DeliveredMessage{Turn: uint64(item), Item: uint64(item), waiting: true}, nil
}

// usageWaitingAgents holds for an idle agent, aliased a, whose run mode does not change, that the
// owner did not ask to stop, and that has a message of its current start that waits and was not
// sent.
const usageWaitingAgents = `a.state = 'idle' AND a.active_turn IS NULL AND a.handoff_mode IS NULL
    AND EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id AND w.start_id = a.start_id AND NOT w.dispatched)
    AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id
        AND NOT i.unknown_start AND i.owner_requested_by IS NOT NULL)`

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
	return sweepEach(ctx, tx, "usage hold", waiting, stopTarget.id, func(tx *store.Tx, agent stopTarget) error {
		_, err := s.promptWaitingMessage(ctx, tx, agent.AgentID, agent.StartID, 0)
		return err
	})
}
