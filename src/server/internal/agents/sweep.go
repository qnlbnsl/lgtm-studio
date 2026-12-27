package agents

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	agentSweepInterval = 30 * time.Second
	stopCommandTTL     = 2 * time.Minute
	// workerStallAfter is how long a working worker may store no output in a turn before it counts
	// as stalled, when no settings of the stall watch are installed. With them, the settings decide.
	workerStallAfter = 10 * time.Minute
)

var errAgentSweep = errors.New("The agent sweep could not finish.")

// Sweep checks the start deadline at the supplied time and retries eligible stops.
func (s *Service) Sweep(ctx context.Context, now time.Time) error {
	return s.sweep(ctx, &now)
}

// RunSweep runs at startup and then at the configured interval until the worker is cancelled.
func (s *Service) RunSweep(ctx context.Context, report func(error)) {
	ticks := time.NewTicker(s.limits.Sweep)
	defer ticks.Stop()
	for ctx.Err() == nil {
		if s.WorkerBoard != nil {
			if err := s.WorkerBoard.RetireCompleted(ctx, s.retireWorker); err != nil && report != nil && ctx.Err() == nil {
				report(err)
			}
			if err := s.closeLeads(ctx, time.Now()); err != nil && report != nil && ctx.Err() == nil {
				report(err)
			}
		}
		if err := s.sweep(ctx, nil); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
	}
}

func (s *Service) sweep(ctx context.Context, now *time.Time) error {
	// A dialog whose machine has no current connection no longer counts, and a dialog whose
	// confirmation a restart of the server lost counts from here, before the waits of the leads are
	// read (issue 1931).
	at := time.Now()
	if now != nil {
		at = *now
	}
	var result error
	for _, part := range []struct {
		name string
		do   func() error
	}{
		{"dialogs of machines without a connection", func() error { return s.ForgetUnconnectedDialogs(ctx) }},
		{"confirmed dialogs", func() error { _, err := s.confirmDialogs(ctx, "", now); return err }},
		{"closing reports", func() error { return s.EndClosings(ctx, at) }},
		{"places on machines", func() error { return s.checkPlaces(ctx) }},
		{"stopped starts", func() error { return s.releaseStoppedStarts(ctx) }},
	} {
		if err := part.do(); err != nil {
			sweepFailed(ctx, part.name, "", err)
			result = errAgentSweep
		}
	}
	var machineIDs []string
	var rules stallRules
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		// The settings of the stall watch hold for the whole sweep. Stage 2, part 9, sprint D.
		var err error
		if rules, err = s.readStallRules(ctx, tx); err != nil {
			return err
		}
		watched, err := s.stallMachines(ctx, tx, rules, now)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT machine_id FROM agents
WHERE state = 'starting' AND start_id IS NOT NULL AND holds_folder
    AND created_at <= COALESCE($1::timestamptz, statement_timestamp()) - interval '8 minutes'
UNION
SELECT machine_id FROM agent_stop_intents
UNION
SELECT n.machine_id FROM agent_waiting_notices n JOIN agents l ON l.id = n.lead_id
WHERE l.state IN ('working', 'idle')
UNION
SELECT machine_id FROM agents
WHERE NOT holds_folder AND (resume_mark IS NOT NULL OR state = 'stopped' AND sign_in_renewal = 'stopping')
UNION`+closingDeadlineMachines+`
ORDER BY machine_id`, now)
		if err != nil {
			return err
		}
		if machineIDs, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		machineIDs = append(machineIDs, watched...)
		if s.modelPolicy != nil {
			rows, err := tx.Query(ctx, `SELECT DISTINCT a.machine_id FROM agents a JOIN model_policy_assignments p ON p.agent_id=a.id AND p.start_id=a.start_id WHERE p.state='blocked' AND a.state NOT IN ('failed','stopped') ORDER BY a.machine_id`)
			if err != nil {
				return err
			}
			blocked, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			machineIDs = append(machineIDs, blocked...)
		}
		return nil
	}); err != nil {
		sweepFailed(ctx, "machines", "", err)
		return errAgentSweep
	}
	// The machines of leads whose workers wait, or that were told of a wait. Issue 1904.
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		waiting, err := s.waitMachines(ctx, tx)
		machineIDs = append(machineIDs, waiting...)
		return err
	}); err != nil {
		sweepFailed(ctx, "waits of workers", "", err)
		result = errAgentSweep
	}
	slices.Sort(machineIDs)
	machineIDs = slices.Compact(machineIDs)
	s.noteWorkerTime(rules)

	for _, machineID := range machineIDs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.sweepMachine(ctx, machineID, now, rules); err != nil {
			sweepFailed(ctx, "machine", machineID, err)
			result = errAgentSweep
		}
	}
	return result
}

// releaseStoppedStarts releases the assignments that stopped starts left behind, so that the reviews of
// their tasks can start (issue 2748). The end of a start releases its own since then. The stored agent
// does not keep the reason of its end, so the result of its start decides: a failed first attempt was
// answered by the runner process that took it, and no report of that start can be lost. The start must
// also have ended clearly before its limit, as at its end.
func (s *Service) releaseStoppedStarts(ctx context.Context) error {
	if s.modelPolicy == nil {
		return nil
	}
	const stuck = `
SELECT a.id, a.start_id, p.task_id FROM agents a
JOIN model_policy_assignments p ON p.agent_id = a.id AND p.start_id = a.start_id
JOIN model_policy_attempts o ON o.resolution_id = p.resolution_id
JOIN link_commands c ON c.id = a.start_id
WHERE a.state = 'stopped' AND a.run_id IS NULL AND NOT a.holds_folder
    AND p.task_id <> '' AND p.state = 'active' AND o.state = 'uncertain'
    AND c.outcome = 'failed' AND c.attempt = 1
    AND c.finished_at < c.created_at + $1::bigint * interval '1 microsecond'`
	type start struct{ AgentID, StartID, TaskID string }
	var starts []start
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, stuck+" ORDER BY a.id", unworkedStartLimit.Microseconds())
		if err != nil {
			return err
		}
		starts, err = pgx.CollectRows(rows, pgx.RowToStructByPos[start])
		return err
	}); err != nil {
		return err
	}
	var result error
	for _, start := range starts {
		released := false
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			// The lock keeps a resume from binding a new start between the check and the release.
			if err := modelpolicy.Lock(ctx, tx); err != nil {
				return err
			}
			var still bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS ("+stuck+" AND a.id = $2 AND a.start_id = $3)",
				unworkedStartLimit.Microseconds(), start.AgentID, start.StartID).Scan(&still); err != nil || !still {
				return err
			}
			var err error
			released, err = s.releaseUnworkedStart(ctx, tx, start.AgentID, start.StartID)
			return err
		}); err != nil {
			if ctx.Err() != nil {
				return err
			}
			// The other starts do not wait for this one.
			sweepFailed(ctx, "stopped start", start.AgentID, err)
			result = errAgentSweep
			continue
		}
		if released {
			slog.InfoContext(ctx, "The assignment of an agent that stopped before it did any work was released.",
				"agent", start.AgentID, "start", start.StartID, "task", start.TaskID)
		}
	}
	return result
}

type stopTarget struct {
	AgentID string
	StartID string
}

func (t stopTarget) id() string { return t.AgentID }

// sweepEach does one part of the sweep for each item, in a savepoint of its own. An item that cannot
// be handled is logged and undone, and never stops the rest of the sweep. The next sweep tries it
// again. An error that repeats the write passes through. A write that has recorded sweepChanges takes
// no other item, and sweepWrites or the next sweep goes on.
func sweepEach[T any](ctx context.Context, tx *store.Tx, part string, items []T, id func(T) string, do func(*store.Tx, T) error) error {
	for _, item := range items {
		if tx.Changes() >= sweepChanges {
			return nil
		}
		if _, err := sweepAlone(ctx, tx, part, id(item), func(tx *store.Tx) error { return do(tx, item) }); err != nil {
			return err
		}
	}
	return nil
}

// sweepAlone reports whether the item was done.
func sweepAlone(ctx context.Context, tx *store.Tx, part, id string, do func(*store.Tx) error) (bool, error) {
	err := tx.Savepoint(ctx, do)
	var stored *store.Error
	if err == nil || ctx.Err() != nil || errors.As(err, &stored) && stored.Retryable() {
		return err == nil, err
	}
	sweepFailed(ctx, part, id, err)
	return false, nil
}

const (
	// sweepChanges is how many changes a write records before it leaves the other items to another
	// write. The rest of the limit is for its last item and for what else the caller records.
	sweepChanges = store.MaxWriteChanges / 2
	// maxSweepWrites bounds the writes of one part of a sweep. The next sweep goes on.
	maxSweepWrites = 256
)

// sweepWrites repeats a write until it has taken every item. An item that is done never comes back.
func (s *Service) sweepWrites(ctx context.Context, write func(context.Context, *store.Tx) error) error {
	for range maxSweepWrites {
		full := false
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			err := write(ctx, tx)
			full = tx.Changes() >= sweepChanges
			return err
		}); err != nil || !full {
			return err
		}
	}
	return nil
}

func sweepFailed(ctx context.Context, part, id string, err error) {
	slog.WarnContext(ctx, "A part of the agent sweep errored.", "part", part, "id", id, "error", err.Error())
}

func (s *Service) sweepMachine(ctx context.Context, machineID string, now *time.Time, rules stallRules) error {
	return s.sweepWrites(ctx, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.Lock(ctx, tx, machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			return nil
		}
		if err != nil {
			return err
		}
		var checkedAt time.Time
		if now == nil {
			if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&checkedAt); err != nil {
				return err
			}
		} else {
			checkedAt = *now
		}
		rows, err := tx.Query(ctx, `
SELECT id, start_id FROM agents
WHERE machine_id = $1 AND state = 'starting' AND start_id IS NOT NULL AND holds_folder
    AND created_at <= $2::timestamptz - interval '8 minutes'
ORDER BY id`, machineID, checkedAt)
		if err != nil {
			return err
		}
		overdue, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
		if err != nil {
			return err
		}
		if err := sweepEach(ctx, tx, "start deadline", overdue, stopTarget.id, func(tx *store.Tx, lead stopTarget) error {
			return s.failHeldLead(ctx, tx, machineID, lead.AgentID, lead.StartID, "start_timed_out", true, true, 1)
		}); err != nil {
			return err
		}
		if s.modelPolicy != nil {
			rows, err := tx.Query(ctx, `SELECT DISTINCT a.id,a.machine_id,a.start_id,a.state FROM agents a JOIN model_policy_assignments p ON p.agent_id=a.id AND p.start_id=a.start_id WHERE a.machine_id=$1 AND p.state='blocked' AND a.state NOT IN ('failed','stopped') ORDER BY a.id`, machineID)
			if err != nil {
				return err
			}
			blocked, err := pgx.CollectRows(rows, pgx.RowToStructByPos[signInAgent])
			if err != nil {
				return err
			}
			if err := sweepEach(ctx, tx, "blocked model", blocked, func(a signInAgent) string { return a.ID }, func(tx *store.Tx, a signInAgent) error {
				if err := s.syncModelSelection(ctx, tx, a.ID, a.StartID); err != nil {
					return err
				}
				return s.stopForSignIn(ctx, tx, machine, a, "model_policy")
			}); err != nil {
				return err
			}
		}
		if err := s.queueHeldStops(ctx, tx, machine); err != nil {
			return err
		}
		held, err := s.actionMachineHeld(ctx, tx, machine)
		if err != nil || !held {
			return err
		}
		if machine.RunsAgents && s.WorkerBoard != nil && s.requests.AskOwner != nil {
			if err := s.superviseWork(ctx, tx, machineID, checkedAt); err != nil {
				return err
			}
		}
		type part struct {
			name string
			do   func(*store.Tx) error
		}
		return sweepEach(ctx, tx, "machine "+machineID, []part{
			{"changes of the run mode", func(tx *store.Tx) error { return s.sweepClosingChanges(ctx, tx, machineID, checkedAt) }},
			// A check that expired without an answer settles much later, so it ends the wait here.
			{"agents that waited for a check", func(tx *store.Tx) error { return s.startCheckedAgents(ctx, tx, machineID) }},
			{"stall watch", func(tx *store.Tx) error { return s.watchStalls(ctx, tx, machine, checkedAt, rules) }},
			// The stored notices go first, so that a wait notice is not held back behind one that this
			// sweep delivers. Issue 1904.
			{"notices", func(tx *store.Tx) error { return s.sendWaitingNotices(ctx, tx, machineID, "") }},
			{"waits of workers", func(tx *store.Tx) error { return s.watchWaits(ctx, tx, machineID, checkedAt) }},
		}, func(p part) string { return p.name }, func(tx *store.Tx, p part) error { return p.do(tx) })
	})
}

// stallSince is the moment from which a worker's silence counts: its last stored output, the
// beginning of its active turn, or the beginning of its run, whichever is latest.
const stallSince = `GREATEST(a.last_output_at, a.started_at,
    (SELECT coalesce(i.turn_opened_at, i.began_at) FROM thread_items i WHERE i.agent_id = a.id AND i.number = a.active_turn))`

// WorkerStall returns how long a working worker may store no output in a turn before it counts as
// stalled: the worker time of the latest sweep, which the text of a worker's notice names.
func (s *Service) WorkerStall() time.Duration {
	if stall, ok := stallWorkerTimes.Load(s); ok {
		return stall.(time.Duration)
	}
	return s.limits.Stall
}

// SendNotice is for a Studio operation on the recipient's own process.
// Cross-agent events require a post and a saved delivery decision.
func (s *Service) SendNotice(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, text string) error {
	if workerID != leadID {
		return errMessageInvalid
	}
	if !validMessageText(text) || !leadReportID.MatchString(leadID) || !leadReportID.MatchString(workerID) {
		return errMessageInvalid
	}
	var destination string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", leadID).Scan(&destination)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_notices (machine_id, lead_id, worker_id, text) VALUES ($1, $2, $3, $4)`,
		destination, leadID, workerID, text); err != nil {
		return err
	}
	if destination == machineID {
		return s.sendWaitingNotices(ctx, tx, machineID, leadID)
	}
	// The sweep on the lead's machine takes its lock before delivering the notice.
	return nil
}

// SendOwnerAnswer stores the answer in the write that closes the tool request.
// The request card identifies the conversation across a resume of the same session.
// The caller holds the machine lock, so a reconnect cannot race this delivery.
func (s *Service) SendOwnerAnswer(ctx context.Context, tx *store.Tx, machineID, agentID, requestID, text string) error {
	if !validMessageText(text) {
		return errMessageInvalid
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text, answered_request_id)
SELECT a.machine_id, a.id, 'owner', $4, t.request_id
FROM agents a JOIN thread_items t ON t.agent_id = a.id
WHERE a.machine_id = $1 AND a.id = $2 AND t.request_id = $3`, machineID, agentID, requestID, text)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errActionNoAgent
	}
	return s.sendWaitingNotices(ctx, tx, machineID, agentID)
}

// retireWaitingAnswerNotices records the undelivered replies of a conversation
// that a fresh session is replacing. Other notices can still reach the agent.
func retireWaitingAnswerNotices(ctx context.Context, tx *store.Tx, agentID string) error {
	rows, err := tx.Query(ctx, `
SELECT n.answered_request_id, n.text, t.turn FROM agent_waiting_notices n
JOIN thread_items t ON t.agent_id = n.lead_id AND t.request_id = n.answered_request_id
WHERE n.lead_id = $1 ORDER BY n.id`, agentID)
	if err != nil {
		return err
	}
	type answer struct {
		RequestID, Text string
		Turn            int64
	}
	answers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[answer])
	if err != nil || len(answers) == 0 {
		return err
	}
	for _, answer := range answers {
		if _, err := tx.Exec(ctx, `
WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING id, start_id, last_item_number, thread_revision
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, delivery, start_id, answered_request_id, undelivered_reason)
SELECT id, last_item_number, $2, transaction_timestamp(), thread_revision, 'user', $3, 'owner', 'not_delivered', start_id, $4, $5 FROM next`,
			agentID, answer.Turn, answer.Text, answer.RequestID, undeliveredReplaced); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM agent_waiting_notices WHERE lead_id = $1 AND answered_request_id IS NOT NULL", agentID); err != nil {
		return err
	}
	// A machine can accumulate many offline answers. Keep the feed update within one reference.
	return recordLeadReference(tx, true, threadTopic, "", "")
}

type waitingNotice struct {
	ID     int64
	LeadID string
	// WorkerID is the agent that the message came from or is about, and empty for the origins
	// owner and LGTM Studio.
	WorkerID string
	// Origin identifies the sender of a notice, post, answer or resumed message.
	Origin string
	Text   string
	// PostID is the post whose wake this is, and empty for every other message.
	PostID string
	// AnsweredRequestID identifies an owner's answer to a tool request.
	AnsweredRequestID string
	// OlderRun is true while the lead is bound to a run that the machine announced before the run
	// of its current stream: its runner restarted, and the inventory has not adopted or failed it.
	OlderRun bool
}

// sendWaitingNotices delivers the waiting notices of one lead, or of every lead of the machine when
// leadID is empty, in order. A lead that cannot receive a notice keeps it and every later one.
// A lead that belongs to an older run of the machine cannot receive one yet. The caller's write
// holds the lock of the machine.
func (s *Service) sendWaitingNotices(ctx context.Context, tx *store.Tx, machineID, leadID string) error {
	_, err := s.dispatchWaitingNotices(ctx, tx, machineID, leadID, 0)
	return err
}

// dispatchWaitingNotices reports whether the notice with targetID sent a
// command. Removing a refused or deferred notice does not wake its recipient.
func (s *Service) dispatchWaitingNotices(ctx context.Context, tx *store.Tx, machineID, leadID string, targetID int64) (bool, error) {
	// An older run is one that the machine announced before the run of its current stream.
	rows, err := tx.Query(ctx, `
SELECT n.id, n.lead_id, coalesce(n.worker_id, ''), n.origin, n.text, coalesce(n.post_id, ''),
    coalesce(n.answered_request_id, ''), EXISTS (
    SELECT FROM agents a
    JOIN link_runs r ON r.machine_id = n.machine_id AND r.run_id = a.run_id
    JOIN link_machines m ON m.machine_id = n.machine_id
    WHERE a.id = n.lead_id AND a.run_id IS DISTINCT FROM m.admitted_run_id)
FROM agent_waiting_notices n
WHERE n.machine_id = $1 AND ($2 = '' OR n.lead_id = $2)
ORDER BY n.id`, machineID, leadID)
	if err != nil {
		return false, err
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waitingNotice])
	if err != nil || len(waiting) == 0 {
		return false, err
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	held, err := s.actionMachineHeld(ctx, tx, machine)
	if err != nil || !held {
		return false, err
	}
	sent := false
	blocked := make(map[string]bool)
	pendingAssignment := make(map[string]bool)
	for _, notice := range waiting {
		if pendingAssignment[notice.LeadID] && notice.AnsweredRequestID == "" {
			continue
		}
		if blocked[notice.LeadID] {
			continue
		}
		if tx.Changes() >= sweepChanges {
			// The next sweep sends the rest.
			break
		}
		if notice.OlderRun {
			// The inventory decides whether the lead was kept, and sends the notice when it is.
			blocked[notice.LeadID] = true
			continue
		}
		result := noticePending
		// A delivered notice leaves the queue in the same step, so that neither happens without the other.
		deliver := func(tx *store.Tx) (err error) {
			if result, err = s.deliverNotice(ctx, tx, machineID, notice); err != nil {
				result = noticePending
			}
			if result != noticePending {
				_, err = tx.Exec(ctx, "DELETE FROM agent_waiting_notices WHERE id = $1", notice.ID)
			}
			return err
		}
		if leadID == "" {
			// A notice that cannot be delivered, or cannot leave the queue, holds back only its own lead.
			var refused error
			var done bool
			done, err = sweepAlone(ctx, tx, "notice", notice.LeadID, func(tx *store.Tx) error {
				err := deliver(tx)
				if errors.Is(err, modelpolicy.ErrAssignment) {
					refused, err = err, nil
				}
				return err
			})
			if !done {
				result = noticePending
			}
			if err == nil {
				err = refused
			}
		} else {
			err = deliver(tx)
		}
		if errors.Is(err, modelpolicy.ErrAssignment) {
			// Keep the board event pending without holding up an owner answer,
			// which has independent authority to open a turn.
			pendingAssignment[notice.LeadID] = true
			continue
		}
		if err != nil {
			return false, err
		}
		if result == noticePending {
			blocked[notice.LeadID] = true
			continue
		}
		if notice.ID == targetID {
			sent = result == noticeSent
		}
	}
	return sent, nil
}

type noticeResult uint8

const (
	noticePending noticeResult = iota
	noticeRetired              // Dropped or transferred to the usage queue.
	noticeSent
)

// deliverNotice tries one notice. Only a stored notice may join the queue
// that waits for the account to reset.
func (s *Service) deliverNotice(ctx context.Context, tx *store.Tx, machineID string, notice waitingNotice) (noticeResult, error) {
	if notice.PostID == "" && (notice.Origin == "agent" || notice.Origin == "notice" && notice.WorkerID != notice.LeadID) {
		return noticeRetired, nil
	}
	if s.WorkerBoard != nil && notice.PostID != "" {
		ok, err := board.PendingDelivery(ctx, tx, notice.PostID, notice.LeadID)
		if err != nil || !ok {
			return noticeRetired, err
		}
	}
	origin := MessageOrigin{Kind: threadMessageOrigins[notice.Origin], AgentID: notice.WorkerID, answeredRequestID: notice.AnsweredRequestID}
	// An answer has the owner's authority, just like SendMessage. Posts and
	// worker notices still need their own continuation checks.
	// Board notifications are stored with the lead as both sender and recipient.
	// A temporarily unavailable assignment must not consume a workflow transition.
	// The next sweep still validates the current assignment before dispatch.
	durable := notice.PostID == "" && notice.WorkerID != "" && notice.WorkerID == notice.LeadID
	if s.modelPolicy != nil && notice.AnsweredRequestID == "" {
		if notice.PostID != "" {
			out, err := s.modelPolicy.ValidateWake(ctx, tx, notice.PostID, notice.LeadID)
			if err != nil {
				return noticePending, err
			}
			if out.Refusal != 0 {
				return noticeRetired, nil
			}
			if out.Validation == nil {
				return noticePending, modelpolicy.ErrAssignment
			}
			origin.Binding = out.Binding
		} else {
			b, err := s.modelPolicy.Binding(ctx, tx, notice.LeadID)
			if errors.Is(err, modelpolicy.ErrAssignment) {
				if durable {
					return noticePending, modelpolicy.ErrAssignment
				}
				return noticeRetired, nil
			}
			if err != nil {
				return noticePending, err
			}
			origin.Binding = b
		}
	}

	delivered, err := s.deliverStored(ctx, tx, machineID, notice.LeadID, origin, notice.Text, true)
	switch {
	case noticeWaits(err):
		return noticePending, nil
	case err != nil && notice.AnsweredRequestID != "":
		// Never consume a saved answer on a failed delivery.
		return noticePending, err
	case errors.Is(err, modelpolicy.ErrAssignment):
		if durable {
			return noticePending, modelpolicy.ErrAssignment
		}
		return noticeRetired, nil
	case errors.Is(err, errActionNoAgent), errors.Is(err, errMessageInvalid):
		// No lead can ever receive it, so it is dropped.
		return noticeRetired, nil
	case err != nil:
		return noticePending, err
	}
	// A delivered wake keeps its post's identifier.
	if err := markMessageItem(ctx, tx, notice.LeadID, delivered.Item, nil, notice.PostID); err != nil {
		return noticePending, err
	}
	// A usage hold stores a future turn without sending a command. A steer
	// also waits for a receipt, but joins an earlier turn.
	if delivered.waiting && delivered.Turn == delivered.Item {
		return noticeRetired, nil
	}
	return noticeSent, nil
}

// noticeWaits reports whether DeliverMessage refused a notice only for now. Each of these
// refusals comes before DeliverMessage writes anything, so the write continues.
func noticeWaits(err error) bool {
	for _, wait := range []error{errChatPromoting, errActionEnded, errActionStopping, errActionStarting, errActionMessagesWaiting, errActionInternal, errModeChanging, errUsageHeld} {
		if errors.Is(err, wait) {
			return true
		}
	}
	return false
}

func (s *Service) queueHeldStops(ctx context.Context, tx *store.Tx, machine machines.Machine) error {
	if s.commands == nil || machine.Approval != machines.ApprovalApproved {
		return nil
	}
	pending, err := s.pendingStops(ctx, tx, machine.ID)
	if err != nil || len(pending) == 0 {
		return err
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	if err != nil || !presence[machine.ID].Held {
		return err
	}
	return sweepEach(ctx, tx, "stop", pending, stopTarget.id, func(tx *store.Tx, stop stopTarget) error {
		return s.queueStopAttempt(ctx, tx, machine.ID, stop)
	})
}

// StreamAdmitted retries pending stops for an approved stream that has finished replay.
func (s *Service) StreamAdmitted(ctx context.Context, tx *store.Tx, admission link.Admission) error {
	// The new connection closes the start gate until its inventory arrives.
	if err := recordMachineFinalLeads(ctx, tx, admission.MachineID); err != nil {
		return err
	}
	if !admission.Ready {
		return nil
	}
	if err := s.queueApprovedStops(ctx, tx, admission.MachineID); err != nil {
		return err
	}
	// Notices that waited while the machine was away leave once it can receive commands.
	return s.sendWaitingNotices(ctx, tx, admission.MachineID, "")
}

func (s *Service) queueApprovedStops(ctx context.Context, tx *store.Tx, machineID string) error {
	if s.commands == nil {
		return nil
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if err != nil || machine.Approval != machines.ApprovalApproved {
		return err
	}
	pending, err := s.pendingStops(ctx, tx, machineID)
	if err != nil {
		return err
	}
	return s.queueStopAttempts(ctx, tx, machineID, pending)
}

// pendingStops returns the stops of a machine that need an attempt. An attempt that expired without
// a result can never be delivered, so it is settled first and no longer blocks the next one.
func (s *Service) pendingStops(ctx context.Context, tx *store.Tx, machineID string) ([]stopTarget, error) {
	rows, err := tx.Query(ctx, "SELECT command_id FROM agent_stop_intents WHERE machine_id = $1 AND command_id IS NOT NULL ORDER BY command_id", machineID)
	if err != nil {
		return nil, err
	}
	queued, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, id := range queued {
		if err := s.commands.ReplaceCommand(ctx, tx, machineID, id, true); err != nil {
			return nil, err
		}
	}
	rows, err = tx.Query(ctx, `
SELECT i.agent_id, i.start_id FROM agent_stop_intents i
WHERE i.machine_id = $1 AND i.command_id IS NULL
    AND (i.unknown_start OR EXISTS (
        SELECT FROM agents a
        WHERE a.machine_id = i.machine_id AND a.id = i.agent_id AND a.start_id = i.start_id
            AND a.holds_folder AND (i.owner_requested_by IS NOT NULL OR a.state IN ('failed', 'stopped'))
    ))
ORDER BY i.agent_id, i.start_id`, machineID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
}

func (s *Service) queueStopAttempts(ctx context.Context, tx *store.Tx, machineID string, pending []stopTarget) error {
	for _, stop := range pending {
		if err := s.queueStopAttempt(ctx, tx, machineID, stop); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) queueStopAttempt(ctx context.Context, tx *store.Tx, machineID string, stop stopTarget) error {
	keep, err := s.keepStoppedCheckout(ctx, tx, machineID, stop.AgentID, stop.StartID, false)
	if err != nil {
		return err
	}
	intent, err := readStopIntent(ctx, tx, machineID, stop.AgentID, stop.StartID)
	if err != nil {
		return err
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: stop.AgentID, StartId: stop.StartID, KeepCheckout: keep, MayRefuse: intent.mayRefuse()}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	return s.installStopCommand(ctx, tx, machineID, stop.AgentID, stop.StartID, commandID)
}
