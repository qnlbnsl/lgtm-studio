package agents

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A lead or a worker that waits gives its process back after a quiet time. It stays idle and keeps its
// session, its task, its folder and its place. The next message or event starts the session again, and what
// waits goes out when the machine reports that start. A chat has its own rule (chat_idle.go), and an
// interactive agent keeps the program that the owner sees in its terminal.

// agentIdleAfter is how long an agent is quiet before it gives its process back.
const agentIdleAfter = 15 * time.Minute

const (
	idleReleasing = "releasing"
	idleReleased  = "released"
	idleWaking    = "waking"

	idleNextCompact       = "compact"
	idleNextReport        = "report"
	idleNextReportAndStop = "report_and_stop"
)

// idleReleaseOf returns the step of an agent's release, or an empty text while it has its process.
func idleReleaseOf(ctx context.Context, tx *store.Tx, agentID string) (string, error) {
	var step string
	err := tx.QueryRow(ctx, "SELECT coalesce(idle_release, '') FROM agents WHERE id = $1", agentID).Scan(&step)
	return step, err
}

// quietAgents holds for an agent, aliased a, that has done nothing since $2 and has nothing open that its
// process still needs. $1 is its machine, $3 the run mode ACP, and $4 and $5 the states of a tool call
// that has not ended.
var quietAgents = `a.machine_id = $1 AND a.state = 'idle' AND a.active_turn IS NULL AND a.start_id IS NOT NULL
    AND a.idle_release IS NULL AND NOT ` + projects.PausedAgent("a") + ` AND a.can_resume_session AND a.session_id IS NOT NULL AND a.holds_folder
    AND a.chat_id IS NULL AND a.start_mode = $3 AND NOT a.writer_closed AND a.handoff_mode IS NULL
    AND a.sign_in_renewal IS NULL AND a.requested_model_id IS NULL AND a.requested_level IS NULL
    AND coalesce(a.idle_since, a.started_at) <= $2 AND (a.last_output_at IS NULL OR a.last_output_at <= $2)
    AND a.run_id = (SELECT m.admitted_run_id FROM link_machines m WHERE m.machine_id = a.machine_id)
    AND NOT EXISTS (SELECT FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
        AND (i.began_at > $2 OR i.turn_opened_at > $2))
    AND NOT EXISTS (SELECT FROM thread_output_items o JOIN thread_items i ON i.agent_id = o.agent_id AND i.number = o.item_number
        WHERE o.agent_id = a.id AND o.start_id = a.start_id AND i.kind = 'tools' AND i.tool_status IN ($4, $5))
    AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id)
    AND NOT EXISTS (SELECT FROM agent_waiting_messages q WHERE q.agent_id = a.id)
    AND NOT EXISTS (SELECT FROM agent_waiting_notices n WHERE n.lead_id = a.id)`

// idleMachines returns the machines on which the sweep has a release or a wake to do.
func (s *Service) idleMachines(ctx context.Context, tx *store.ReadTx, now time.Time) ([]string, error) {
	rows, err := tx.Query(ctx, `
SELECT DISTINCT a.machine_id FROM agents a
WHERE a.idle_release = $1
    OR a.idle_release = $2 AND (a.idle_next IS NOT NULL OR EXISTS (SELECT FROM agent_waiting_messages q WHERE q.agent_id = a.id))
    OR a.idle_release IS NULL AND a.state = 'idle' AND a.can_resume_session AND a.chat_id IS NULL
        AND coalesce(a.idle_since, a.started_at) <= $3`, idleReleasing, idleReleased, now.Add(-s.limits.Idle))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// releaseIdleAgents ends the process of each quiet agent of the machine, and sends the stop of a release
// again that settled without a result. The caller holds the lock of the machine, which can receive commands.
func (s *Service) releaseIdleAgents(ctx context.Context, tx *store.Tx, machineID string, now time.Time, rules stallRules) error {
	rows, err := tx.Query(ctx, `
SELECT idle_stop_id FROM agents WHERE machine_id = $1 AND idle_release = $2 AND idle_stop_id IS NOT NULL ORDER BY id`, machineID, idleReleasing)
	if err != nil {
		return err
	}
	sent, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range sent {
		if err := s.commands.ReplaceCommand(ctx, tx, machineID, id, true); err != nil {
			return err
		}
	}
	if rows, err = tx.Query(ctx, `
SELECT a.id, a.start_id FROM agents a WHERE a.machine_id = $1 AND a.idle_release = $2 AND a.idle_stop_id IS NULL AND a.state = 'idle'
    AND a.handoff_mode IS NULL AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id)
ORDER BY a.id`, machineID, idleReleasing); err != nil {
		return err
	}
	again, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
	if err != nil {
		return err
	}
	if err := sweepEach(ctx, tx, "idle agent", again, stopTarget.id, func(tx *store.Tx, agent stopTarget) error {
		return s.stopIdleProcess(ctx, tx, machineID, agent)
	}); err != nil {
		return err
	}

	cutoff := now.Add(-s.limits.Idle)
	if rows, err = tx.Query(ctx, `
SELECT a.id, a.start_id, a.owner_harness_default, `+UsageLimitedTurn+` FROM agents a WHERE `+quietAgents+`
ORDER BY a.id`, machineID, cutoff, modeACP, linkv1.ToolStatus_TOOL_STATUS_PENDING, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS); err != nil {
		return err
	}
	type quietAgent struct {
		AgentID, StartID      string
		OwnerDefault, Limited bool
	}
	quiet, err := pgx.CollectRows(rows, pgx.RowToStructByPos[quietAgent])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "idle agent", quiet, func(a quietAgent) string { return a.AgentID }, func(tx *store.Tx, agent quietAgent) error {
		if agent.Limited && rules.on && rules.usageWait > 0 {
			// The stall watch tries this turn again.
			return nil
		}
		if waiting, err := s.requestWaiting(ctx, tx, agent.AgentID, cutoff); err != nil || waiting {
			return err
		}
		// A queued list of drawings keeps no process. It goes on without one, and its notice wakes the agent.
		if pending, err := s.runsPending(ctx, tx, []string{agent.AgentID}, nil); err != nil || pending {
			return err
		}
		if s.modelPolicy != nil && !agent.OwnerDefault {
			// The next start goes on with the assignment, so an agent whose assignment cannot move keeps its process.
			if ok, err := s.modelPolicy.CanContinue(ctx, tx, agent.AgentID, agent.StartID); err != nil || !ok {
				return err
			}
		}
		return s.stopIdleProcess(ctx, tx, machineID, stopTarget{AgentID: agent.AgentID, StartID: agent.StartID})
	})
}

// stopIdleProcess sends the stop of a release. It is no stop of the agent, so it leaves no stop intent.
func (s *Service) stopIdleProcess(ctx context.Context, tx *store.Tx, machineID string, agent stopTarget) error {
	id, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: agent.AgentID, StartId: agent.StartID, KeepCheckout: true}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET idle_release = $2, idle_stop_id = $3 WHERE id = $1", agent.AgentID, idleReleasing, id)
	return err
}

// settleIdleStop lets the sweep send the stop of a release again. A done stop waits for AgentEnded.
func settleIdleStop(ctx context.Context, tx *store.Tx, settlement link.Settlement, agentID string) error {
	if settlement.Outcome == link.OutcomeDone {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE agents SET idle_stop_id = NULL WHERE id = $1 AND idle_stop_id = $2", agentID, settlement.Command.GetId())
	return err
}

// idleProcessEnded applies the end of a process that an idle agent gave back. It reports whether the end
// belonged to a release. A stop of the agent that came in between goes on as an ordinary stop.
func (s *Service) idleProcessEnded(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, lead *leadReportState, intent *stopIntent) (bool, error) {
	if lead.state != "idle" || intent != nil {
		return false, nil
	}
	step, err := idleReleaseOf(ctx, tx, agentID)
	if err != nil || step != idleReleasing {
		return step == idleReleased, err
	}
	if err := s.requestStartEnded(ctx, tx, agentID, startID, StartEndedForModeChange); err != nil {
		return true, err
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET idle_release = $2, idle_stop_id = NULL, run_id = NULL WHERE id = $1", agentID, idleReleased); err != nil {
		return true, err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agentID); err != nil {
		return true, err
	}
	if paused, err := agentPaused(ctx, tx, agentID); err != nil {
		return true, err
	} else if paused {
		return true, recordPauseCount(ctx, tx, agentID)
	}
	return true, s.wakeWaitingAgents(ctx, tx, machineID, agentID, true)
}

// wakeWaitingAgents wakes each released agent of the machine for which something waits, or only the one
// of the identifier.
func (s *Service) wakeWaitingAgents(ctx context.Context, tx *store.Tx, machineID, agentID string, mayCheck bool) error {
	rows, err := tx.Query(ctx, `
SELECT a.id, a.idle_next IS NOT NULL OR EXISTS (SELECT FROM agent_waiting_messages q WHERE q.agent_id = a.id)
FROM agents a WHERE a.machine_id = $1 AND ($2 = '' OR a.id = $2) AND a.idle_release = $3
    AND (a.idle_next IS NOT NULL OR EXISTS (SELECT FROM agent_waiting_messages q WHERE q.agent_id = a.id)
        OR EXISTS (SELECT FROM agent_waiting_notices n WHERE n.lead_id = a.id))
ORDER BY a.role <> 'lead', a.id`, machineID, agentID, idleReleased)
	if err != nil {
		return err
	}
	type waitingAgent struct {
		ID    string
		Wakes bool
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waitingAgent])
	if err != nil {
		return err
	}
	for _, agent := range waiting {
		if agent.Wakes {
			err = s.wakeIdle(ctx, tx, machineID, agent.ID, mayCheck)
		} else {
			// A notice that nobody needs any more wakes no agent.
			err = s.sendWaitingNotices(ctx, tx, machineID, agent.ID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Wake outcomes before any new observation. The queue holds the owner's message.
//
// Outcome             Assignment   Agent start   Queue       Owner sees / Resume
// Started             new          new           deliver     running
// Placement pending   previous     previous      keep        idle, sweep retries
// Permanent or error  previous     previous      keep        failed, recheck on Resume
// Failed or stopped   previous     attempted     keep        failed or stopped, Resume held task
//
// wakeIdle starts the session of a released agent again, without a turn. An agent that cannot start yet
// stays released, and the next event or sweep tries again. An agent that cannot start at all fails with the
// reason, and the owner's messages stay for its next start. The caller holds the lock of the machine.
func (s *Service) wakeIdle(ctx context.Context, tx *store.Tx, machineID, agentID string, mayCheck bool) error {
	var startID string
	err := tx.QueryRow(ctx, `
SELECT a.start_id FROM agents a WHERE a.id = $1 AND a.idle_release = $2 AND a.state = 'idle' AND a.handoff_mode IS NULL
    AND NOT `+projects.PausedAgent("a")+`
    AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id)`, agentID, idleReleased).Scan(&startID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return nil
	}
	if err != nil {
		return err
	}
	if held, err := s.actionMachineHeld(ctx, tx, machine); err != nil || !held {
		return err
	}
	if out, err := s.accountOutOfUsage(ctx, tx, agentID); err != nil || out {
		return err
	}
	standing, err := s.signInStanding(ctx, tx, machineID, agentID)
	if err != nil {
		return err
	}
	if standing.ID != "" {
		known, err := s.startStanding(ctx, tx, machineID, "", standing.ID)
		if err != nil {
			return err
		}
		if known.Refused != "" || standing.Replaced && !standing.works() {
			if waits, err := s.awaitsSignInCheck(ctx, tx, machineID, agentID, mayCheck); err != nil || waits {
				return err
			}
			if known.Refused != "" {
				return s.failWake(ctx, tx, agentID, startID, refusedSignIn(known))
			}
			return s.failWake(ctx, tx, agentID, startID, errResumeSignedOut)
		}
	}
	err = tx.Savepoint(ctx, func(tx *store.Tx) error {
		if err := s.giveBackFolder(ctx, tx, agentID, startID); err != nil {
			return err
		}
		if _, err := s.resumeLocked(ctx, tx, machineID, agentID, resumeRequest{automatic: true, withoutTurn: true, idle: true}); err != nil {
			return err
		}
		// The new start reads the agent's setup as it is now.
		_, err := s.setupRenewed(ctx, tx, agentID)
		return err
	})
	if err == nil || errors.Is(err, errResumeNotReady) || errors.Is(err, errChatCapacity) {
		return nil
	}
	if !failsAlone(ctx, err) {
		return err
	}
	if !errors.Is(err, modelpolicy.ErrAssignment) || errors.Is(err, modelpolicy.ErrPlacementPending) {
		if waits, checkErr := s.waitsForSignInCheck(ctx, tx, machineID, agentID, err, mayCheck); checkErr != nil || waits {
			return checkErr
		}
	}
	switch {
	case errors.Is(err, modelpolicy.ErrPlacementPending), errors.Is(err, errResumeChecking),
		errors.Is(err, projects.ErrLeadChoiceUnavailable), errors.Is(err, projects.ErrLeadSignInUnavailable),
		errors.Is(err, projects.ErrPaused), errors.Is(err, errResumeFolderHeld), errors.Is(err, errResumeBranchHeld):
		return nil
	default:
		return s.failWake(ctx, tx, agentID, startID, err)
	}
}

// giveBackFolder releases what the ended start of an agent held. A resume takes it again.
func (s *Service) giveBackFolder(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	if err := s.projects.ReleaseLeadFolder(ctx, tx, agentID, nil); err != nil {
		return err
	}
	if err := projects.RemoveFolderHold(ctx, tx, agentID, startID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE agents SET holds_folder = false WHERE id = $1", agentID)
	return err
}

func (s *Service) failWake(ctx context.Context, tx *store.Tx, agentID, startID string, cause error) error {
	if err := s.giveBackFolder(ctx, tx, agentID, startID); err != nil {
		return err
	}
	if err := recordLeadFolderNeighbours(ctx, tx, agentID); err != nil {
		return err
	}
	var turn int64
	if err := tx.QueryRow(ctx, "SELECT last_turn FROM agents WHERE id = $1", agentID).Scan(&turn); err != nil {
		return err
	}
	var refusal *workflow.Refusal
	why, reason := "", "other"
	if errors.As(cause, &refusal) {
		why, reason = truncateSubject(refusal.Sentence), refusal.Failure
	} else {
		why = truncateSubject(whyNotStarted(ctx, cause))
	}
	switch {
	case errors.Is(cause, selection.ErrLevelNotOffered):
		reason = "level_not_offered"
	case errors.Is(cause, modelpolicy.ErrAssignment):
		reason = "model_unavailable"
	case errors.Is(cause, errResumeSignedOut):
		reason = "signed_out"
	}
	if err := s.noteAtStep(ctx, tx, agentID, why); err != nil {
		return err
	}
	return s.finishLeadState(ctx, tx, agentID, "failed", reason, false, false, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, why)
}

// deliverToReleased stores a message for an agent without a process and wakes the agent. A message that may
// not wait in the queue is refused as for an agent that starts, and its sender tries again.
func (s *Service) deliverToReleased(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, origin MessageOrigin, text string, queue bool) (DeliveredMessage, error) {
	out, err := s.accountOutOfUsage(ctx, tx, lead.agentID)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if !queue {
		if out {
			return DeliveredMessage{}, errUsageHeld
		}
		if err := s.wakeIdle(ctx, tx, machineID, lead.agentID, true); err != nil {
			return DeliveredMessage{}, err
		}
		return DeliveredMessage{}, errActionStarting
	}
	delivered, err := queueUnsentMessage(ctx, tx, lead, origin, text, out)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if err := s.wakeIdle(ctx, tx, machineID, lead.agentID, true); err != nil {
		return DeliveredMessage{}, err
	}
	// A wake moved the message to the new start.
	return delivered, tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id = $1", lead.agentID).Scan(&delivered.startID)
}

// wakeFor asks a released agent for its closing report or a compaction once it has its process again.
func (s *Service) wakeFor(ctx context.Context, tx *store.Tx, machineID, agentID, next string) error {
	if _, err := tx.Exec(ctx, `
UPDATE agents SET idle_next = CASE WHEN idle_next = $3 THEN idle_next ELSE $2 END WHERE id = $1`, agentID, next, idleNextReportAndStop); err != nil {
		return err
	}
	return s.wakeIdle(ctx, tx, machineID, agentID, true)
}

// awake hands an agent that has its process again the oldest message that waits, or what it was woken for.
// The caller sends the notices afterwards.
func (s *Service) awake(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) error {
	var next string
	if err := tx.QueryRow(ctx, "SELECT coalesce(idle_next, '') FROM agents WHERE id = $1", agentID).Scan(&next); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET idle_release = NULL, idle_previous_start = NULL, idle_next = NULL WHERE id = $1", agentID); err != nil {
		return err
	}
	lead := actionLead{agentID: agentID, startID: &startID, state: "idle"}
	if next == idleNextCompact {
		_, err := s.compactAgent(ctx, tx, machineID, lead)
		if noticeWaits(err) {
			err = nil
		}
		return err
	}
	if prompted, err := s.promptWaitingMessage(ctx, tx, agentID, startID, 0); err != nil || prompted || next == "" {
		return err
	}
	var noticed bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM agent_waiting_notices WHERE lead_id = $1)", agentID).Scan(&noticed); err != nil || noticed {
		return err
	}
	closes := next == idleNextReportAndStop
	if step, err := s.settleSession(ctx, tx, machineID, agentID, closes); err != nil || step != closingSettled || !closes {
		return err
	}
	return s.stopClosed(ctx, tx, machineID, lead)
}

// undoIdleWake restores the evidence of earlier work before a failed or
// stopped wake ends. For a temporary refusal, retry names the exact start
// that can safely go back to sleep with its queue and folder.
func (s *Service) undoIdleWake(ctx context.Context, tx *store.Tx, agentID, retry string) (bool, error) {
	var start, previous string
	var ownerDefault bool
	err := tx.QueryRow(ctx, `SELECT start_id,idle_previous_start,owner_harness_default FROM agents a
 WHERE id=$1 AND idle_release='waking' AND idle_previous_start IS NOT NULL AND run_id IS NULL
 AND ($2='' OR start_id=$2 AND NOT EXISTS(SELECT 1 FROM agent_stop_intents WHERE agent_id=a.id AND start_id=a.start_id))`, agentID, retry).Scan(&start, &previous, &ownerDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !ownerDefault && s.modelPolicy != nil {
		restored, err := s.modelPolicy.RestoreContinuation(ctx, tx, agentID, start, previous)
		if err != nil || !restored {
			return false, err
		}
	}
	if retry == "" {
		// Keep the attempted start for receipts and messages. Resume needs
		// the verified start of the restored assignment until its next launch.
		_, err = tx.Exec(ctx, "UPDATE agents SET idle_release=NULL WHERE id=$1", agentID)
		return true, err
	}
	if _, err = tx.Exec(ctx, `UPDATE agents SET state='idle', idle_release='released', start_id=$2,
 idle_previous_start=NULL,idle_woken_at=NULL,start_without_turn=false,
 start_installing_at=NULL,start_installing_tool=NULL WHERE id=$1`, agentID, previous); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, "UPDATE folder_holds SET start_id=$3 WHERE agent_id=$1 AND start_id=$2", agentID, start, previous); err != nil {
		return false, err
	}
	if err = rebindWaitingMessages(ctx, tx, agentID, previous); err != nil {
		return false, err
	}
	if s.Continued != nil {
		if err = s.Continued(ctx, tx, agentID, start, previous); err != nil {
			return false, err
		}
	}
	if err = s.syncModelSelection(ctx, tx, agentID, previous); err != nil {
		return false, err
	}
	return true, recordLeadReference(tx, false, "agents", "", agentID)
}
