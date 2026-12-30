package agents

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
)

// The run mode is the type of an agent, and a change of it is a change of type: the earlier
// writer of the session closes, and a start in the other mode resumes the same session. Nobody
// holds the conversation. The interactive parity design of 2026-12-04, rules 1 to 8.
const (
	modeACP         = webv1.RunMode_RUN_MODE_ACP
	modeInteractive = webv1.RunMode_RUN_MODE_INTERACTIVE

	changeNone     = webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
	changeChanging = webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_CHANGING
	changeFailed   = webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_FAILED
)

// The causes of a failed change, as the agent's record shows them.
const (
	causeNotIdle      = "The program did not become idle."
	causeCloseFailed  = "The earlier start did not close."
	causeStartErrored = "The start in the new run mode errored."
	causeSessionGone  = "The start in the new run mode did not continue the session."
	causeCannotResume = "The agent could not start in the new run mode."
	// The closing start of a change got changeReleaseStops stops and never reported its release.
	causeReleaseUnconfirmed = "The earlier program did not confirm its release."
)

var (
	errModeChanging = store.NewDomainError("The agent's run mode is changing.")
	errModeSession  = store.NewDomainError("The agent has no saved session.")
)

// modeState is the run mode of an agent and the steps of a change of it.
type modeState struct {
	change      webv1.RunModeChangeState
	runMode     webv1.RunMode
	startMode   webv1.RunMode
	writerFence int64
	sessionID   *string
	terminalID  *string
	terminalRun *string
	nativeState linkv1.AgentTerminalState
	// stopID is the stop or the close that the change sent to the earlier writer, until it settles.
	stopID *string
	// closing says that the earlier writer was asked to close.
	closing bool
	// targetMode is the mode of the start that the change opens. It is set while a change runs,
	// and while a failed change starts the earlier mode again.
	targetMode *webv1.RunMode
	// replacement says that the current start is the one that the change opened.
	replacement bool
	// closed says that the earlier writer is gone and no start of the change runs yet.
	closed bool
}

// changing says that a change, or the restart of the earlier mode after a failed change, runs.
func (c modeState) changing() bool { return c.targetMode != nil }

func readModeState(ctx context.Context, tx *store.Tx, agentID string) (modeState, error) {
	var c modeState
	err := tx.QueryRow(ctx, `
SELECT run_mode_change, run_mode, start_mode, writer_fence, session_id, terminal_id, terminal_state,
    terminal_run_id, handoff_stop_id, handoff_closing, handoff_mode, handoff_replacement, writer_closed
FROM agents WHERE id = $1`, agentID).Scan(&c.change, &c.runMode, &c.startMode, &c.writerFence, &c.sessionID,
		&c.terminalID, &c.nativeState, &c.terminalRun, &c.stopID, &c.closing, &c.targetMode, &c.replacement, &c.closed)
	return c, err
}

// modeChangeRuns says whether a change of the agent's run mode runs. A message, a steer and a
// compaction wait for its end; a notice waits in the lead's queue of notices.
func modeChangeRuns(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	var runs bool
	err := tx.QueryRow(ctx, "SELECT handoff_mode IS NOT NULL FROM agents WHERE id = $1", id).Scan(&runs)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return runs, err
}

// ChangeAgentRunMode changes the run mode of an agent on the same session (rules 2 to 5 and 8).
func (s *Service) ChangeAgentRunMode(ctx context.Context, req *connect.Request[webv1.ChangeAgentRunModeRequest]) (*connect.Response[webv1.ChangeAgentRunModeResponse], error) {
	id, target := req.Msg.GetAgentId(), req.Msg.GetRunMode()
	if target != modeACP && target != modeInteractive {
		return nil, invalidActionID()
	}
	if err := validateActionAgent(ctx, id); err != nil {
		return nil, err
	}
	response := new(webv1.ChangeAgentRunModeResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceChangeAgentRunModeProcedure, id, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			if lead.final() {
				return errActionEnded
			}
			c, err := readModeState(ctx, tx, id)
			if err != nil {
				return err
			}
			if c.changing() {
				if c.change == changeChanging && *c.targetMode == target {
					return nil
				}
				return errModeChanging
			}
			if c.runMode == target {
				return nil
			}
			if target == modeInteractive {
				var harness string
				if err := tx.QueryRow(ctx, "SELECT harness FROM agents WHERE id = $1", id).Scan(&harness); err != nil {
					return err
				}
				if harnesssettings.Support(harness, machine.Harnesses) != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE {
					return harnesssettings.ErrInteractiveUnavailable
				}
			}
			if err := checkChangeWriter(ctx, tx, machine.ID, lead, c); err != nil {
				return err
			}
			c.change, c.targetMode = changeChanging, &target
			if _, err := tx.Exec(ctx, `
UPDATE agents SET run_mode_change = $2, run_mode_change_cause = NULL, handoff_mode = $3 WHERE id = $1`,
				id, c.change, target); err != nil {
				return err
			}
			if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
				return err
			}
			switch {
			case c.closed:
				return s.startChange(ctx, tx, machine.ID, id, c)
			case c.startMode == modeInteractive:
				// The keeper refuses keys, waits for the program's idle moment, and closes it (rule 4).
				return s.closeForChange(ctx, tx, machine.ID, id, *lead.startID, c)
			default:
				// The running turn stops, and the ACP session closes (rule 3).
				if lead.activeTurn != nil {
					if err := s.cancelReply(ctx, tx, machine.ID, lead, uint64(*lead.activeTurn)); err != nil {
						return err
					}
				}
				return s.stopForChange(ctx, tx, machine.ID, id, *lead.startID, c)
			}
		}, target.String())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// checkChangeWriter refuses a change while the agent has no session to continue, is starting, or
// stops.
func checkChangeWriter(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, c modeState) error {
	if lead.startID == nil || c.sessionID == nil || *c.sessionID == "" {
		return errModeSession
	}
	if lead.state == "starting" && !c.closed {
		return errActionStarting
	}
	intent, err := readStopIntent(ctx, tx, machineID, lead.agentID, *lead.startID)
	if err != nil {
		return err
	}
	if intent != nil {
		return errActionStopping
	}
	if !c.closed && c.startMode == modeInteractive && c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_UNSPECIFIED {
		// The program has not reported its session yet.
		return errActionStarting
	}
	return nil
}

// stopForChange stops the earlier writer and keeps its checkout (rule 5).
func (s *Service) stopForChange(ctx context.Context, tx *store.Tx, machineID, id, startID string, c modeState) error {
	if c.stopID != nil {
		return nil
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: id, StartId: startID, KeepCheckout: true}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET handoff_stop_id = $2, handoff_closing = true WHERE id = $1", id, commandID)
	return err
}

// closeForChange asks the keeper of an interactive start to close its program at the next idle
// moment (rule 4). The server does not guess that moment.
func (s *Service) closeForChange(ctx context.Context, tx *store.Tx, machineID, id, startID string, c modeState) error {
	if c.stopID != nil {
		return nil
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{AgentId: id, StartId: startID}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET handoff_stop_id = $2, handoff_closing = true WHERE id = $1", id, commandID)
	return err
}

// startChange starts the agent in the change's mode on the same session, without a turn.
func (s *Service) startChange(ctx context.Context, tx *store.Tx, machineID, id string, c modeState) error {
	_, err := s.resumeLocked(ctx, tx, machineID, id, resumeRequest{handoffMode: c.targetMode})
	switch {
	case errors.Is(err, errResumeNotReady), errors.Is(err, projects.ErrPaused):
		// Inventory opens the gate and retries this durable change, and so does the end of a pause.
		return nil
	case failsAlone(ctx, err):
		cause := causeCannotResume
		if publicRefusal(err) != nil || !automaticResumeRefused(err) && !errors.Is(err, errModeSession) {
			cause = whyNotStarted(ctx, err)
		}
		return s.failChange(ctx, tx, machineID, id, c, cause)
	default:
		return err
	}
}

// failChange ends a change that did not finish (rule 6). A writer that still runs keeps the agent
// in its earlier mode. Without one, the earlier mode starts again on the session; when it cannot,
// or when it was that start that failed, the agent fails with the cause, as a failed start does.
func (s *Service) failChange(ctx context.Context, tx *store.Tx, machineID, id string, c modeState, cause string) error {
	restoring := c.change == changeFailed
	if !c.closed || restoring {
		if _, err := tx.Exec(ctx, `
UPDATE agents SET run_mode_change = $2, run_mode_change_cause = coalesce(run_mode_change_cause, $3), handoff_mode = NULL,
    handoff_stop_id = NULL, handoff_release_start = NULL, handoff_release_by = NULL, handoff_release_stops = 0, handoff_closing = false, handoff_replacement = false WHERE id = $1`, id, changeFailed, cause); err != nil {
			return err
		}
		if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
			return err
		}
		if !c.closed {
			return s.afterChange(ctx, tx, machineID, id)
		}
		return s.failClosedAgent(ctx, tx, id, cause)
	}
	earlier := c.runMode
	c.change, c.targetMode = changeFailed, &earlier
	if _, err := tx.Exec(ctx, `
UPDATE agents SET run_mode_change = $2, run_mode_change_cause = $3, handoff_mode = $4,
    handoff_stop_id = NULL, handoff_release_start = NULL, handoff_release_by = NULL, handoff_release_stops = 0, handoff_closing = false WHERE id = $1`, id, changeFailed, cause, earlier); err != nil {
		return err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
		return err
	}
	return s.startChange(ctx, tx, machineID, id, c)
}

// failClosedAgent fails an agent whose writer is closed and whose earlier mode cannot start again.
func (s *Service) failClosedAgent(ctx context.Context, tx *store.Tx, id, cause string) error {
	var turn int64
	if err := tx.QueryRow(ctx, "SELECT last_turn FROM agents WHERE id = $1", id).Scan(&turn); err != nil {
		return err
	}
	if err := s.noteAtStep(ctx, tx, id, cause); err != nil {
		return err
	}
	return s.finishLeadState(ctx, tx, id, "failed", "other", false, false, turn,
		webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, cause)
}

// completeChange makes the mode of the running start the agent's mode, and delivers what waited
// during the change.
func (s *Service) completeChange(ctx context.Context, tx *store.Tx, machineID, id, startID string, c modeState) error {
	next := changeNone
	if c.change == changeFailed {
		next = changeFailed
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET run_mode = start_mode, run_mode_change = $2,
    run_mode_change_cause = CASE WHEN $2 = 3 THEN run_mode_change_cause END, handoff_mode = NULL,
    handoff_stop_id = NULL, handoff_release_start = NULL, handoff_release_by = NULL, handoff_release_stops = 0, handoff_closing = false, handoff_replacement = false WHERE id = $1`, id, next); err != nil {
		return err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
		return err
	}
	if err := rebindWaitingMessages(ctx, tx, id, startID); err != nil {
		return err
	}
	return s.afterChange(ctx, tx, machineID, id)
}

// afterChange sends what waited during a change: choices, the next message, and the notices.
func (s *Service) afterChange(ctx context.Context, tx *store.Tx, machineID, id string) error {
	if err := s.SendHeldChoices(ctx, tx, machineID, id); err != nil {
		return err
	}
	var startID *string
	var idle bool
	if err := tx.QueryRow(ctx, "SELECT start_id, state = 'idle' AND active_turn IS NULL FROM agents WHERE id = $1", id).Scan(&startID, &idle); err != nil {
		return err
	}
	if startID != nil && idle {
		if sent, err := s.promptWaitingMessage(ctx, tx, id, *startID, 0); err != nil || sent {
			return err
		}
	}
	return s.sendWaitingNotices(ctx, tx, machineID, id)
}

// rebindWaitingMessages moves the messages that waited at the writer boundary to the new start.
func rebindWaitingMessages(ctx context.Context, tx *store.Tx, id, startID string) error {
	_, err := tx.Exec(ctx, `
WITH rebound AS (
    UPDATE agent_waiting_messages SET start_id = $2
    WHERE agent_id = $1 AND NOT dispatched AND start_id <> $2 RETURNING item
)
UPDATE thread_items SET start_id = $2
WHERE agent_id = $1 AND number IN (SELECT item FROM rebound)`, id, startID)
	if err != nil {
		return err
	}
	var hasAttachments bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('attachments') IS NOT NULL").Scan(&hasAttachments); err != nil || !hasAttachments {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE attachments SET sent_start_id = $2 WHERE agent_id = $1 AND sent_start_id <> $2
AND sent_item IN (SELECT item FROM agent_waiting_messages WHERE agent_id = $1 AND start_id = $2 AND NOT dispatched)`, id, startID)
	return err
}

// changeReleased advances a change after the exact cleanup of the earlier writer. An ordinary stop
// takes precedence. It reports whether the release belonged to the change.
func (s *Service) changeReleased(ctx context.Context, tx *store.Tx, machineID, id, startID string,
	lead *leadReportState, intent *stopIntent, firstCommit *string, startFailed bool, message string) (bool, error) {
	c, err := readModeState(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if c.terminalID != nil {
		if err := terminals.EndAgent(ctx, tx, *c.terminalID, id, false); err != nil {
			return false, err
		}
	}
	if lead.final() || intent != nil && intent.ownerRequestedBy != nil || !c.changing() {
		return false, nil
	}
	if c.closed {
		return true, nil
	}
	if c.change == changeFailed && c.replacement {
		// The earlier mode could not start again either: the ordinary release fails the agent.
		_, err := tx.Exec(ctx, `
UPDATE agents SET handoff_mode = NULL, handoff_stop_id = NULL, handoff_release_start = NULL, handoff_release_by = NULL, handoff_release_stops = 0, handoff_closing = false, handoff_replacement = false
WHERE id = $1`, id)
		return false, err
	}
	if err := s.projects.ReleaseLeadFolder(ctx, tx, id, firstCommit); err != nil {
		return true, err
	}
	if err := projects.RemoveFolderHold(ctx, tx, id, startID); err != nil {
		return true, err
	}
	// Both the replacement and a fallback to the earlier mode resume this session.
	// If neither can start, the final agent failure closes its remaining questions.
	if err := s.requestStartEnded(ctx, tx, id, startID, StartEndedForModeChange); err != nil {
		return true, err
	}
	if intent != nil {
		if err := s.deleteStopIntent(ctx, tx, machineID, id, startID); err != nil {
			return true, err
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET writer_closed = true, state = 'idle', active_turn = NULL, chat_idle_since = NULL, holds_folder = false, `+clearTerminalDialog+`,
    handoff_stop_id = NULL, handoff_release_start = NULL, handoff_release_by = NULL, handoff_release_stops = 0, handoff_closing = false, state_thread_revision = thread_revision WHERE id = $1`, id); err != nil {
		return true, err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
		return true, err
	}
	c.closed, c.closing, c.stopID = true, false, nil
	if c.replacement || startFailed {
		cause := causeStartErrored
		if message != "" && len(message) <= 1024 {
			cause = message
		}
		return true, s.failChange(ctx, tx, machineID, id, c, cause)
	}
	return true, s.startChange(ctx, tx, machineID, id, c)
}

// ApplyAgentIdleClose applies the keeper's answer to CloseWhenIdle. A program that did not become
// idle keeps the agent in the interactive mode, and the change fails (rule 6). Without a change it is the
// keeper's refusal of the stop of a finished agent.
func (s *Service) ApplyAgentIdleClose(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentIdleClose) error {
	lead, err := readLeadForReport(ctx, tx, machineID, report.GetAgentId(), report.GetStartId())
	if err != nil || lead == nil || lead.final() || lead.runID == nil || *lead.runID != report.GetRunId() {
		return err
	}
	c, err := readModeState(ctx, tx, report.AgentId)
	if err == nil && c.change != changeChanging && uint64(c.writerFence) == report.GetWriterFence() &&
		report.GetOutcome() == linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE {
		return s.stopRefused(ctx, tx, machineID, report)
	}
	if err != nil || c.change != changeChanging || c.closed || c.replacement || c.startMode != modeInteractive ||
		uint64(c.writerFence) != report.GetWriterFence() {
		return err
	}
	switch report.GetOutcome() {
	case linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING:
		// The program closes. Its AgentEnded opens the next start, and a deadline bounds the wait.
		return s.markClosing(ctx, tx, report.AgentId, report.GetStartId())
	case linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE:
		// The keeper names its cause when it is not the program's turn, as a decision it could not save.
		cause := causeNotIdle
		if report.GetCause() != "" {
			cause = report.GetCause()
		}
		return s.failChange(ctx, tx, machineID, report.AgentId, c, cause)
	}
	return nil
}

// settleChangeStop fails a change whose stop or close did not finish while the earlier writer still
// runs. A done command is not proof that the writer is gone: the exact AgentEnded report is.
func (s *Service) settleChangeStop(ctx context.Context, tx *store.Tx, settlement link.Settlement, id, startID string) error {
	if settlement.Outcome == link.OutcomeDone {
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, settlement.MachineID, id, startID)
	if err != nil || lead == nil || lead.final() {
		return err
	}
	c, err := readModeState(ctx, tx, id)
	if err != nil || c.stopID == nil || *c.stopID != settlement.Command.GetId() || c.closed {
		return err
	}
	if closing, err := closingConfirmed(ctx, tx, id, startID); err != nil || closing {
		return err
	}
	return s.failChange(ctx, tx, settlement.MachineID, id, c, causeCloseFailed)
}

// SettleCloseWhenIdle settles the keeper's CloseWhenIdle.
func (s *Service) SettleCloseWhenIdle(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	request := settlement.Command.GetCloseWhenIdle()
	return s.settleChangeStop(ctx, tx, settlement, request.GetAgentId(), request.GetStartId())
}

// ApplyAgentTerminal matches the machine, start, producer, terminal and writer fence before using
// a keeper's report.
func (s *Service) ApplyAgentTerminal(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentTerminalReport) error {
	return s.ApplyAgentTerminalObserved(ctx, tx, machineID, report, time.Time{})
}

// ApplyAgentTerminalObserved applies a terminal report as ApplyAgentTerminal does, with the time at
// which the keeper observed the terminal, by which a dialog's wait is measured (issue 1931).
func (s *Service) ApplyAgentTerminalObserved(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentTerminalReport, observed time.Time) error {
	lead, err := readLeadForReport(ctx, tx, machineID, report.GetAgentId(), report.GetStartId())
	if err != nil || lead == nil || lead.final() {
		return err
	}
	c, err := readModeState(ctx, tx, report.AgentId)
	if err != nil || c.closed || c.startMode != modeInteractive || c.terminalID == nil ||
		*c.terminalID != report.GetTerminalId() || uint64(c.writerFence) != report.GetWriterFence() ||
		lead.runID != nil && *lead.runID != report.GetRunId() {
		return err
	}
	if lead.runID == nil {
		run, err := machineCurrentRun(ctx, tx, machineID)
		if err != nil || run != report.GetRunId() {
			return err
		}
	}
	if c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED {
		return nil
	}
	if c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_UNSPECIFIED &&
		report.GetState() != linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY &&
		report.GetState() != linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED {
		return nil
	}
	c.nativeState, c.terminalRun = report.GetState(), &report.RunId
	// The state is stored with the dialog's text (issue 1931).
	if err := s.applyTerminalDialog(ctx, tx, report, c.terminalRun, observed); err != nil {
		return err
	}
	return s.progressInteractive(ctx, tx, machineID, report.AgentId, report.StartId, lead.runID, c)
}

// progressInteractive admits the terminal of a ready interactive start, and finishes a change to
// the interactive mode once its program runs.
func (s *Service) progressInteractive(ctx context.Context, tx *store.Tx, machineID, id, startID string, runID *string, c modeState) error {
	if c.terminalID == nil || c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_UNSPECIFIED {
		return nil
	}
	if c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED {
		return terminals.EndAgent(ctx, tx, *c.terminalID, id, false)
	}
	if runID == nil || c.terminalRun == nil || *runID != *c.terminalRun {
		return nil
	}
	if err := terminals.AdmitAgent(ctx, tx, *c.terminalID, id, machineID, c.writerFence); err != nil {
		return err
	}
	if c.changing() && c.replacement {
		return s.completeChange(ctx, tx, machineID, id, startID, c)
	}
	return nil
}

// resumeClosedChanges starts the changes whose earlier writer closed while the machine could not
// take a start.
func (s *Service) resumeClosedChanges(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE machine_id = $1 AND writer_closed AND state = 'idle' AND handoff_mode IS NOT NULL ORDER BY id",
		machineID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		c, err := readModeState(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.startChange(ctx, tx, machineID, id, c); err != nil {
			return err
		}
	}
	return nil
}
