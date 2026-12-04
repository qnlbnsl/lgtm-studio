package agents

import (
	"context"
	"errors"
	"math"
	"strconv"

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

const (
	modeACP         = webv1.RunMode_RUN_MODE_ACP
	modeInteractive = webv1.RunMode_RUN_MODE_INTERACTIVE

	controlAgent          = webv1.AgentControl_AGENT_CONTROL_AGENT
	controlTakingOver     = webv1.AgentControl_AGENT_CONTROL_TAKING_OVER
	controlOwner          = webv1.AgentControl_AGENT_CONTROL_OWNER
	controlGivingBack     = webv1.AgentControl_AGENT_CONTROL_GIVING_BACK
	controlTakeOverFailed = webv1.AgentControl_AGENT_CONTROL_TAKE_OVER_FAILED
	controlGiveBackFailed = webv1.AgentControl_AGENT_CONTROL_GIVE_BACK_FAILED
)

var (
	errControlChanged = store.NewDomainError("The agent changed.")
	errControlHeld    = store.NewDomainError("The owner does not hold the agent.")
	errControlBusy    = store.NewDomainError("The agent's control is changing.")
	errControlSession = store.NewDomainError("The agent has no saved session.")
)

type agentControl struct {
	control     webv1.AgentControl
	revision    int64
	startMode   webv1.RunMode
	writerFence int64
	sessionID   *string
	terminalID  *string
	terminalRun *string
	nativeState linkv1.AgentTerminalState
	stopID      *string
	closing     bool
	targetMode  *webv1.RunMode
	replacement bool
	closed      bool
}

func readAgentControl(ctx context.Context, tx *store.Tx, agentID string) (agentControl, error) {
	var c agentControl
	err := tx.QueryRow(ctx, `
SELECT control, control_revision, start_mode, writer_fence, session_id, terminal_id, terminal_state,
    terminal_run_id, handoff_stop_id, handoff_closing, handoff_mode, handoff_replacement, writer_closed
FROM agents WHERE id = $1`, agentID).Scan(&c.control, &c.revision, &c.startMode, &c.writerFence, &c.sessionID,
		&c.terminalID, &c.nativeState, &c.terminalRun, &c.stopID, &c.closing, &c.targetMode, &c.replacement, &c.closed)
	return c, err
}

// TakeOverAgent accepts one revisioned handoff under the same lock as messages and reports.
func (s *Service) TakeOverAgent(ctx context.Context, req *connect.Request[webv1.TakeOverAgentRequest]) (*connect.Response[webv1.TakeOverAgentResponse], error) {
	id, revision := req.Msg.GetAgentId(), req.Msg.GetControlRevision()
	if err := validateActionAgent(ctx, id); err != nil {
		return nil, err
	}
	response := new(webv1.TakeOverAgentResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceTakeOverAgentProcedure, id, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			if lead.final() {
				return errActionEnded
			}
			var harness string
			if err := tx.QueryRow(ctx, "SELECT harness FROM agents WHERE id = $1", id).Scan(&harness); err != nil {
				return err
			}
			if harnesssettings.Support(harness, machine.Harnesses) != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE {
				return harnesssettings.ErrInteractiveUnavailable
			}
			c, err := readAgentControl(ctx, tx, id)
			if err != nil {
				return err
			}
			if revision != uint64(c.revision) {
				return errControlChanged
			}
			if c.control == controlOwner {
				response.ControlRevision = revision
				return nil
			}
			switch c.control {
			case controlAgent, controlTakeOverFailed, controlGiveBackFailed:
			default:
				return errControlBusy
			}
			if err := checkHandoffWriter(ctx, tx, machine.ID, lead, c); err != nil {
				return err
			}
			c.revision++
			c.control = controlTakingOver
			target := modeInteractive
			c.targetMode = &target
			response.ControlRevision = uint64(c.revision)
			if err := saveHandoff(ctx, tx, id, c); err != nil {
				return err
			}
			switch {
			case c.closed:
				return s.startHandoff(ctx, tx, machine.ID, id, c)
			case !c.closing && c.startMode == modeInteractive && c.nativeState != linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED:
				response.ControlRevision++
				return s.completeHandoff(ctx, tx, machine.ID, id, *lead.startID, c, controlOwner)
			default:
				if lead.activeTurn != nil && c.stopID == nil {
					if err := s.cancelReply(ctx, tx, machine.ID, lead, uint64(*lead.activeTurn)); err != nil {
						return err
					}
				}
				return s.stopForHandoff(ctx, tx, machine.ID, id, *lead.startID, c)
			}
		}, strconv.FormatUint(revision, 10))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// GiveBackAgent revokes the terminal's input and advances once the native program is idle.
func (s *Service) GiveBackAgent(ctx context.Context, req *connect.Request[webv1.GiveBackAgentRequest]) (*connect.Response[webv1.GiveBackAgentResponse], error) {
	id, revision, mode := req.Msg.GetAgentId(), req.Msg.GetControlRevision(), req.Msg.GetRunMode()
	if err := validateActionAgent(ctx, id); err != nil {
		return nil, err
	}
	if mode != modeACP && mode != modeInteractive {
		return nil, invalidActionID()
	}
	response := new(webv1.GiveBackAgentResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceGiveBackAgentProcedure, id, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			if lead.final() {
				return errActionEnded
			}
			c, err := readAgentControl(ctx, tx, id)
			if err != nil {
				return err
			}
			if revision != uint64(c.revision) {
				return errControlChanged
			}
			if c.control != controlOwner && c.control != controlGiveBackFailed {
				return errControlHeld
			}
			if err := checkHandoffWriter(ctx, tx, machine.ID, lead, c); err != nil {
				return err
			}
			c.revision++
			c.control, c.targetMode = controlGivingBack, &mode
			response.ControlRevision = uint64(c.revision)
			if err := saveHandoff(ctx, tx, id, c); err != nil {
				return err
			}
			if c.terminalID != nil {
				if err := terminals.SetAgentOwner(ctx, tx, *c.terminalID, id, -c.revision); err != nil {
					return err
				}
			}
			if c.closed {
				return s.startHandoff(ctx, tx, machine.ID, id, c)
			}
			if c.closing || c.startMode == modeACP {
				return s.stopForHandoff(ctx, tx, machine.ID, id, *lead.startID, c)
			}
			if err := s.advanceGiveBack(ctx, tx, machine.ID, id, *lead.startID, c); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT control_revision FROM agents WHERE id = $1", id).Scan(&response.ControlRevision)
		}, strconv.FormatUint(revision, 10), mode.String())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func checkHandoffWriter(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, c agentControl) error {
	if lead.startID == nil || c.sessionID == nil || *c.sessionID == "" {
		return errControlSession
	}
	if lead.state == "starting" && !c.closing || c.revision >= math.MaxInt64-1 {
		return errControlBusy
	}
	intent, err := readStopIntent(ctx, tx, machineID, lead.agentID, *lead.startID)
	if err != nil {
		return err
	}
	if intent != nil {
		return errActionStopping
	}
	if !c.closed && c.startMode == modeInteractive && !c.closing &&
		c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_UNSPECIFIED {
		return errControlBusy
	}
	return nil
}

func saveHandoff(ctx context.Context, tx *store.Tx, id string, c agentControl) error {
	if _, err := tx.Exec(ctx, `
UPDATE agents SET control = $2, control_revision = $3, handoff_mode = $4 WHERE id = $1`,
		id, c.control, c.revision, c.targetMode); err != nil {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id)
}

func (s *Service) stopForHandoff(ctx context.Context, tx *store.Tx, machineID, id, startID string, c agentControl) error {
	if c.stopID != nil {
		return nil
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: id, StartId: startID}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET handoff_stop_id = $2, handoff_closing = true WHERE id = $1", id, commandID)
	return err
}

func (s *Service) startHandoff(ctx context.Context, tx *store.Tx, machineID, id string, c agentControl) error {
	_, err := s.resumeLocked(ctx, tx, machineID, id, resumeRequest{handoffMode: c.targetMode})
	switch {
	case errors.Is(err, errResumeNotReady):
		// Inventory opens the gate and retries this durable handoff.
		return nil
	case automaticResumeRefused(err), errors.Is(err, errControlSession):
		return failHandoff(ctx, tx, id, c)
	default:
		return err
	}
}

func (s *Service) advanceGiveBack(ctx context.Context, tx *store.Tx, machineID, id, startID string, c agentControl) error {
	if c.closing {
		return s.stopForHandoff(ctx, tx, machineID, id, startID, c)
	}
	if c.nativeState != linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE &&
		c.nativeState != linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY {
		return nil
	}
	if c.targetMode == nil {
		return errActionInternal
	}
	var stillWorking bool
	if err := tx.QueryRow(ctx, "SELECT active_turn IS NOT NULL FROM agents WHERE id = $1", id).Scan(&stillWorking); err != nil || stillWorking {
		return err
	}
	if *c.targetMode == modeInteractive {
		return s.completeHandoff(ctx, tx, machineID, id, startID, c, controlAgent)
	}
	return s.stopForHandoff(ctx, tx, machineID, id, startID, c)
}

func (s *Service) completeHandoff(ctx context.Context, tx *store.Tx, machineID, id, startID string, c agentControl, next webv1.AgentControl) error {
	c.revision++
	if c.terminalID != nil && next == controlOwner {
		if err := terminals.SetAgentOwner(ctx, tx, *c.terminalID, id, c.revision); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET control = $2, control_revision = $3, run_mode = start_mode, handoff_mode = NULL,
    handoff_stop_id = NULL, handoff_closing = false, handoff_replacement = false WHERE id = $1`, id, next, c.revision); err != nil {
		return err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
		return err
	}
	if next != controlAgent {
		return nil
	}
	if err := s.SendHeldChoices(ctx, tx, machineID, id); err != nil {
		return err
	}
	if sent, err := s.promptWaitingMessage(ctx, tx, id, startID, 0); err != nil || sent {
		return err
	}
	return s.sendWaitingNotices(ctx, tx, machineID, id)
}

func failHandoff(ctx context.Context, tx *store.Tx, id string, c agentControl) error {
	switch c.control {
	case controlTakingOver:
		c.control = controlTakeOverFailed
	case controlGivingBack:
		c.control = controlGiveBackFailed
	default:
		return nil
	}
	return saveHandoff(ctx, tx, id, c)
}

// handoffReleased advances only after cleanup of the exact writer. An ordinary stop takes precedence.
func (s *Service) handoffReleased(ctx context.Context, tx *store.Tx, machineID, id, startID string,
	lead *leadReportState, intent *stopIntent, firstCommit *string, startFailed bool) (bool, error) {
	c, err := readAgentControl(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if c.terminalID != nil {
		if err := terminals.EndAgent(ctx, tx, *c.terminalID, id); err != nil {
			return false, err
		}
	}
	if lead.final() || intent != nil && intent.ownerRequestedBy != nil {
		return false, nil
	}
	switch c.control {
	case controlTakingOver, controlGivingBack, controlTakeOverFailed, controlGiveBackFailed:
	default:
		return false, nil
	}
	if c.closed {
		return true, nil
	}
	if err := s.projects.ReleaseLeadFolder(ctx, tx, id, firstCommit); err != nil {
		return true, err
	}
	if err := projects.RemoveFolderHold(ctx, tx, id, startID); err != nil {
		return true, err
	}
	if err := s.requestStartEnded(ctx, tx, id, startID, "agent_ended"); err != nil {
		return true, err
	}
	if intent != nil {
		if err := s.deleteStopIntent(ctx, tx, machineID, id, startID); err != nil {
			return true, err
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET writer_closed = true, state = 'idle', active_turn = NULL, holds_folder = false,
    handoff_stop_id = NULL, handoff_closing = false, state_thread_revision = thread_revision WHERE id = $1`, id); err != nil {
		return true, err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", id); err != nil {
		return true, err
	}
	if c.replacement || startFailed || !c.closing {
		return true, failHandoff(ctx, tx, id, c)
	}
	if c.control == controlGivingBack || c.control == controlTakingOver {
		return true, s.startHandoff(ctx, tx, machineID, id, c)
	}
	return true, nil
}

// ApplyAgentTerminal matches the machine, start, producer, terminal and writer fence before using
// a keeper's report. The control revision may change without restarting the native writer.
func (s *Service) ApplyAgentTerminal(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentTerminalReport) error {
	lead, err := readLeadForReport(ctx, tx, machineID, report.GetAgentId(), report.GetStartId())
	if err != nil || lead == nil || lead.final() {
		return err
	}
	c, err := readAgentControl(ctx, tx, report.AgentId)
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
	if _, err := tx.Exec(ctx, "UPDATE agents SET terminal_state = $2, terminal_run_id = $3 WHERE id = $1",
		report.AgentId, c.nativeState, c.terminalRun); err != nil {
		return err
	}
	return s.progressInteractive(ctx, tx, machineID, report.AgentId, report.StartId, lead.runID, c)
}

func (s *Service) progressInteractive(ctx context.Context, tx *store.Tx, machineID, id, startID string, runID *string, c agentControl) error {
	if c.terminalID == nil || c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_UNSPECIFIED {
		return nil
	}
	if c.nativeState == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED {
		return terminals.EndAgent(ctx, tx, *c.terminalID, id)
	}
	if runID == nil || c.terminalRun == nil || *runID != *c.terminalRun {
		return nil
	}
	if err := terminals.AdmitAgent(ctx, tx, *c.terminalID, id, machineID); err != nil {
		return err
	}
	switch {
	case c.control == controlTakingOver && c.replacement:
		return s.completeHandoff(ctx, tx, machineID, id, startID, c, controlOwner)
	case c.control == controlGivingBack && !c.replacement:
		return s.advanceGiveBack(ctx, tx, machineID, id, startID, c)
	default:
		return nil
	}
}

func (s *Service) resumeClosedHandoffs(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE machine_id = $1 AND writer_closed AND state = 'idle' AND control IN ($2, $3) ORDER BY id",
		machineID, controlTakingOver, controlGivingBack)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		c, err := readAgentControl(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.startHandoff(ctx, tx, machineID, id, c); err != nil {
			return err
		}
	}
	return nil
}

// settleHandoffStop records a missing close confirmation without treating command success as
// proof that the writer is gone. The exact AgentEnded report is the proof.
func (s *Service) settleHandoffStop(ctx context.Context, tx *store.Tx, machineID, id, startID, commandID string) error {
	lead, err := readLeadForReport(ctx, tx, machineID, id, startID)
	if err != nil || lead == nil || lead.final() {
		return err
	}
	c, err := readAgentControl(ctx, tx, id)
	if err != nil || c.stopID == nil || *c.stopID != commandID {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET handoff_stop_id = NULL WHERE id = $1", id); err != nil {
		return err
	}
	return failHandoff(ctx, tx, id, c)
}
