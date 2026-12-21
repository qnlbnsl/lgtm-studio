package agents

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
			if err := s.WorkerBoard.RetireCompleted(ctx, s.StopWorker); err != nil && report != nil && ctx.Err() == nil {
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
	if err := s.ForgetUnconnectedDialogs(ctx); err != nil {
		return errAgentSweep
	}
	if _, err := s.confirmDialogs(ctx, "", now); err != nil {
		return errAgentSweep
	}
	var machineIDs []string
	var rules stallRules
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		// The settings of the stall watch hold for the whole sweep. Stage 2, part 9, sprint D.
		var err error
		if rules, err = s.readStallRules(ctx, tx); err != nil {
			return err
		}
		watched, err := stallMachines(ctx, tx, rules, now)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT machine_id FROM agents
WHERE state = 'starting' AND start_id IS NOT NULL AND holds_folder
    AND created_at <= COALESCE($1::timestamptz, statement_timestamp()) - interval '8 minutes'
UNION
SELECT machine_id FROM agent_stop_intents WHERE command_id IS NULL
UNION
SELECT n.machine_id FROM agent_waiting_notices n JOIN agents l ON l.id = n.lead_id
WHERE l.state IN ('working', 'idle')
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
		// The machines of leads whose workers wait, or that were told of a wait. Issue 1904.
		waiting, err := s.waitMachines(ctx, tx)
		if err != nil {
			return err
		}
		machineIDs = append(machineIDs, waiting...)
		slices.Sort(machineIDs)
		machineIDs = slices.Compact(machineIDs)
		return nil
	}); err != nil {
		return errAgentSweep
	}
	s.noteWorkerTime(rules)

	var result error
	for _, machineID := range machineIDs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.sweepMachine(ctx, machineID, now, rules); err != nil {
			result = errAgentSweep
		}
	}
	return result
}

type stopTarget struct {
	AgentID string
	StartID string
}

func (s *Service) sweepMachine(ctx context.Context, machineID string, now *time.Time, rules stallRules) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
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
		for _, lead := range overdue {
			if err := s.failHeldLead(ctx, tx, machineID, lead.AgentID, lead.StartID, "start_timed_out", true, true, 1); err != nil {
				return err
			}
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
			for _, a := range blocked {
				if err = s.syncModelSelection(ctx, tx, a.ID, a.StartID); err != nil {
					return err
				}
				if err = s.stopForSignIn(ctx, tx, machine, a, "model_policy"); err != nil {
					return err
				}
			}
		}
		if err := s.queueHeldStops(ctx, tx, machine); err != nil {
			return err
		}
		held, err := s.actionMachineHeld(ctx, tx, machine)
		if err != nil || !held {
			return err
		}
		if err := s.sweepClosingChanges(ctx, tx, machineID, checkedAt); err != nil {
			return err
		}
		if err := s.watchStalls(ctx, tx, machine, checkedAt, rules); err != nil {
			return err
		}
		// The stored notices go first, so that a wait notice is not held back behind one that this
		// sweep delivers. Issue 1904.
		if err := s.sendWaitingNotices(ctx, tx, machineID, ""); err != nil {
			return err
		}
		return s.watchWaits(ctx, tx, machineID, checkedAt)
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

// SendNotice stores a notice about a worker as a message to its lead, in the caller's write, which
// holds the lock of the machine. The lead receives it at once when it is working or idle, its
// machine is connected, and it belongs to the run of the machine's current stream. Otherwise the
// notice waits, and the server sends it once the lead can receive it: after its start, after a
// turn, after a resume, after the machine connects, after the inventory adopts the lead into the
// new run of a restarted client, or at the next sweep. Notices to one lead leave in the order
// they were stored.
func (s *Service) SendNotice(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, text string) error {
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
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, delivery, start_id, answered_request_id)
SELECT id, last_item_number, $2, transaction_timestamp(), thread_revision, 'user', $3, 'owner', 'not_delivered', start_id, $4 FROM next`,
			agentID, answer.Turn, answer.Text, answer.RequestID); err != nil {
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
	// of its current stream: its client restarted, and the inventory has not adopted or failed it.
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
		if notice.OlderRun {
			// The inventory decides whether the lead was kept, and sends the notice when it is.
			blocked[notice.LeadID] = true
			continue
		}
		result, err := s.deliverNotice(ctx, tx, machineID, notice, true)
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
		if _, err := tx.Exec(ctx, "DELETE FROM agent_waiting_notices WHERE id = $1", notice.ID); err != nil {
			return false, err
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
func (s *Service) deliverNotice(ctx context.Context, tx *store.Tx, machineID string, notice waitingNotice, queue bool) (noticeResult, error) {
	origin := MessageOrigin{Kind: threadMessageOrigins[notice.Origin], AgentID: notice.WorkerID, answeredRequestID: notice.AnsweredRequestID}
	// An answer has the owner's authority, just like SendMessage. Posts and
	// worker notices still need their own continuation checks.
	// Board notifications are stored with the lead as both sender and recipient.
	// A temporarily unavailable assignment must not consume a workflow transition.
	// The next sweep still validates the current assignment before dispatch.
	durable := queue && notice.PostID == "" && notice.WorkerID != "" && notice.WorkerID == notice.LeadID
	if s.modelPolicy != nil && notice.AnsweredRequestID == "" {
		if notice.PostID != "" {
			out, err := s.modelPolicy.ValidateWake(ctx, tx, notice.PostID, notice.LeadID)
			if err != nil {
				return noticePending, err
			}
			if out.Refusal != 0 {
				return noticeRetired, nil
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

	delivered, err := s.deliverStored(ctx, tx, machineID, notice.LeadID, origin, notice.Text, queue)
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

// deliverNoticeNow delivers a notice that is not stored in the queue of waiting notices, and
// reports whether it is done. It is not delivered while a stored notice of the lead still waits,
// so that the notices reach the lead in order, while the lead belongs to an older run of the
// machine, or while the machine is not held. It never joins the queue of an account's reset,
// where its text would wait and grow stale: a lead whose account is out of usage cannot receive it
// now, and the caller makes a new notice later. Issues 1904 and 134.
func (s *Service) deliverNoticeNow(ctx context.Context, tx *store.Tx, machineID string, notice waitingNotice) (bool, error) {
	var waits bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agent_waiting_notices WHERE lead_id = $1) OR EXISTS (
    SELECT FROM agents a
    JOIN link_runs r ON r.machine_id = $2 AND r.run_id = a.run_id
    JOIN link_machines m ON m.machine_id = $2
    WHERE a.id = $1 AND a.run_id IS DISTINCT FROM m.admitted_run_id)`, notice.LeadID, machineID).Scan(&waits)
	if err != nil || waits {
		return false, err
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if held, err := s.actionMachineHeld(ctx, tx, machine); err != nil || !held {
		return false, err
	}
	result, err := s.deliverNotice(ctx, tx, machineID, notice, false)
	return result != noticePending, err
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
	pending, err := pendingStops(ctx, tx, machine.ID)
	if err != nil || len(pending) == 0 {
		return err
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	if err != nil || !presence[machine.ID].Held {
		return err
	}
	return s.queueStopAttempts(ctx, tx, machine.ID, pending)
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
	pending, err := pendingStops(ctx, tx, machineID)
	if err != nil {
		return err
	}
	return s.queueStopAttempts(ctx, tx, machineID, pending)
}

func pendingStops(ctx context.Context, tx *store.Tx, machineID string) ([]stopTarget, error) {
	rows, err := tx.Query(ctx, `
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
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: stop.AgentID, StartId: stop.StartID}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	return s.installStopCommand(ctx, tx, machineID, stop.AgentID, stop.StartID, commandID)
}
