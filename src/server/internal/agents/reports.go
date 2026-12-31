package agents

import (
	"cmp"
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
)

const leadRefreshKey = "!refresh"

var leadReportID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type leadReportState struct {
	state          string
	runID          *string
	activeTurn     *int64
	lastTurn       int64
	holdsFolder    bool
	signInID       *string
	signInRevision *int64
}

func (lead *leadReportState) final() bool {
	return lead.state == "failed" || lead.state == "stopped"
}

func readLeadForReport(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (*leadReportState, error) {
	var lead leadReportState
	err := tx.QueryRow(ctx, `
SELECT state, run_id, active_turn, last_turn, holds_folder, sign_in_id, sign_in_revision FROM agents
WHERE machine_id = $1 AND id = $2 AND start_id = $3`, machineID, agentID, startID).
		Scan(&lead.state, &lead.runID, &lead.activeTurn, &lead.lastTurn, &lead.holdsFolder, &lead.signInID, &lead.signInRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &lead, nil
}

// ApplyAgentStartInstalling saves the development tool that a start waits for, or the end of the wait.
// The time limit of the start counts from this report (sweep.go). A repeated report changes nothing, so
// that it cannot extend an installation.
func (s *Service) ApplyAgentStartInstalling(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStartInstalling) error {
	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) ||
		report.GetTool() != "" && !validLeadReportText(report.GetTool(), 64) {
		return nil
	}
	updated, err := tx.Exec(ctx, `
UPDATE agents SET start_installing_tool = NULLIF($4, ''), start_installing_at = clock_timestamp()
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND state = 'starting' AND run_id IS NULL AND holds_folder
    AND start_installing_tool IS DISTINCT FROM NULLIF($4, '')`,
		report.AgentId, machineID, report.StartId, report.GetTool())
	if err != nil || updated.RowsAffected() == 0 {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.AgentId)
}

// ApplyAgentStarted binds the producer once, inside the machine-locked report write. The same
// interactive producer reports a new session when the owner clears the conversation.
func (s *Service) ApplyAgentStarted(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarted) (err error) {
	defer func() {
		if err == nil {
			err = s.advanceHarnessRestarts(ctx, tx, machineID, report.GetAgentId(), false)
		}
	}()

	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) ||
		!validLeadReportText(report.GetSessionId(), 256) ||
		!validOptionalLeadReportText(report.CheckedOutBranch, 1024) ||
		!validOptionalLeadReportText(report.ModelId, 128) ||
		!validOptionalLeadReportText(report.EffortId, 128) ||
		!validOptionalLeadReportText(report.ModeId, 128) ||
		!validOptionalLeadReportText(report.WorktreePath, 8192) || !foldertarget.ValidRoots(report.RootCommits) {
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil || lead == nil {
		return err
	}
	if lead.runID != nil && (*lead.runID != report.RunId || lead.final()) {
		return nil
	}
	if s.modelPolicy != nil {
		requested, err := s.modelPolicy.Selection(ctx, tx, report.AgentId, report.StartId)
		if err != nil {
			return err
		}
		if requested != nil {
			if err = s.modelPolicy.Observe(ctx, tx, report.AgentId, report.StartId, report.ObservedSelection); err != nil {
				return err
			}
			if err = s.syncModelSelection(ctx, tx, report.AgentId, report.StartId); err != nil {
				return err
			}
			report = proto.CloneOf(report)
			report.ModelId = proto.String(requested.Requested.Selection.ModelId)
			report.EffortId = proto.String(requested.Requested.Selection.EffortId)
		}
	}
	// The roots describe the folder that the start opened, whatever the state of the lead.
	if err := recordStartRoots(ctx, tx, machineID, report); err != nil {
		return err
	}
	if lead.runID != nil {
		if *lead.runID != report.RunId || lead.final() {
			return nil
		}
		updated, err := tx.Exec(ctx, `
UPDATE agents SET session_id = $2, context_used_tokens = NULL, context_window_tokens = NULL,
    context_observed_at = NULL, context_event_number = NULL
WHERE id = $1 AND start_mode = $3 AND NOT writer_closed AND session_id IS DISTINCT FROM $2`,
			report.AgentId, report.SessionId, modeInteractive)
		if err != nil || updated.RowsAffected() == 0 {
			return err
		}
		return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.AgentId)
	}
	if lead.final() {
		// The opening turn already has a saved user item. The run lets late output match it.
		_, err := tx.Exec(ctx, "UPDATE agents SET run_id = $2 WHERE id = $1", report.AgentId, report.RunId)
		return err
	}
	if lead.state != "starting" {
		return nil
	}
	c, err := readModeState(ctx, tx, report.AgentId)
	if err != nil {
		return err
	}
	if c.sessionID == nil && lead.signInID != nil {
		source, session, err := pendingRestore(ctx, tx, report.AgentId)
		if err != nil {
			return err
		}
		if source != "" && session != report.SessionId {
			return s.failSettledLead(ctx, tx, machineID, settlementTarget{
				agentID: report.AgentId, startID: report.StartId, kind: link.CommandStartAgent,
			}, "session_missing", lead.holdsFolder, false)
		}
		if source != "" {
			if err := s.retireTransferredAnswers(ctx, tx, source); err != nil {
				return err
			}
			if s.SeedRestoredSession != nil {
				if err := s.SeedRestoredSession(ctx, tx, machineID, report); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE native_session_backups SET transferred=true
				WHERE id=(SELECT backup_id FROM native_session_restores WHERE agent_id=$1)`, report.AgentId); err != nil {
				return err
			}
		}
	}
	if (c.replacement || c.startMode == modeInteractive) && c.sessionID != nil && *c.sessionID != report.SessionId {
		if c.replacement {
			// The start of the change opened another session: it stops, and its release fails the
			// change (rule 6).
			return s.stopForChange(ctx, tx, machineID, report.AgentId, report.StartId, c)
		}
		return s.failSettledLead(ctx, tx, machineID, settlementTarget{
			agentID: report.AgentId, startID: report.StartId, kind: link.CommandStartAgent,
		}, "session_missing", lead.holdsFolder, false)
	}

	// A start that resumed a session without a turn becomes idle, and every other start works on
	// its opening turn. A start that opened another session than the saved one clears the reading
	// of the context window, because the reading belongs to the old session.
	// A confirmed start clears the model and the effort that the keeper of an earlier start read
	// back from its terminal: an ACP session reports its own, and a terminal is read again.
	var opened *int64
	err = tx.QueryRow(ctx, `
UPDATE agents SET run_id = $2, session_id = $3, mode_id = $6,
    -- A harness may omit its model report. Keep the chat's inherited choice for resume.
    model_id = coalesce($4, CASE WHEN chat_id IS NOT NULL THEN model_id END),
    effort_id = coalesce($5, CASE WHEN chat_id IS NOT NULL THEN effort_id END),
    observed_model_id = NULL, observed_effort_id = NULL, started_at = clock_timestamp(),
    context_used_tokens = CASE WHEN session_id IS DISTINCT FROM $3 THEN NULL ELSE context_used_tokens END,
    context_window_tokens = CASE WHEN session_id IS DISTINCT FROM $3 THEN NULL ELSE context_window_tokens END,
    context_observed_at = CASE WHEN session_id IS DISTINCT FROM $3 THEN NULL ELSE context_observed_at END,
    context_event_number = CASE WHEN session_id IS DISTINCT FROM $3 THEN NULL ELSE context_event_number END,
    state = CASE WHEN start_without_turn THEN 'idle' ELSE 'working' END,
    idle_since = CASE WHEN chat_id IS NULL AND start_without_turn THEN clock_timestamp() END,
    chat_idle_since = CASE WHEN chat_id IS NOT NULL AND start_without_turn THEN clock_timestamp() END,
    active_turn = CASE WHEN start_without_turn THEN NULL ELSE start_turn END,
    start_without_turn = false, state_thread_revision = thread_revision, can_resume_session = $8,
    -- A worker with a branch keeps the worktree that its first start made; a resume reports none.
    worktree_path = CASE WHEN branch IS NULL THEN NULL ELSE coalesce($7, worktree_path) END
WHERE id = $1 RETURNING active_turn`, report.AgentId, report.RunId, report.SessionId, report.ModelId, report.EffortId, report.ModeId,
		report.WorktreePath, report.CanResumeSession).Scan(&opened)
	if err != nil {
		return err
	}
	// The owner may have ended the import while this start was in flight.
	// Its acknowledgement cannot count as a request to resume the session.
	stopping, err := Stopping(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil {
		return err
	}
	if !stopping {
		if err := board.AcceptImportStart(ctx, tx, report.AgentId); err != nil {
			return err
		}
	}
	if s.Workflows != nil {
		if err := s.Workflows.Received(ctx, tx, report.AgentId); err != nil {
			return err
		}
	}
	if opened != nil {
		if err := s.openedTurn(ctx, tx, report.AgentId, report.StartId, *opened); err != nil {
			return err
		}
		// An ACP agent starts with its opening message, and an interactive program reads it later.
		if c.startMode == modeACP {
			if err := settleOpenedWith(ctx, tx, report.AgentId, report.StartId, *opened, true); err != nil {
				return err
			}
		}
	}
	if err := s.projects.RecordLeadBranch(ctx, tx, report.AgentId, report.CheckedOutBranch); err != nil {
		return err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.AgentId); err != nil {
		return err
	}
	if c.changing() && c.replacement && c.startMode == modeACP {
		if err := s.completeChange(ctx, tx, machineID, report.AgentId, report.StartId, c); err != nil {
			return err
		}
		return s.recordAgentOutcome(ctx, tx, machineID, report.AgentId, signInStarted)
	}
	if c.startMode == modeInteractive {
		if err := s.progressInteractive(ctx, tx, machineID, report.AgentId, report.StartId, &report.RunId, c); err != nil {
			return err
		}
	}
	if c.changing() {
		return nil
	}
	// Record the start before renewing an idle agent that needs a newer sign-in.
	if err := s.recordAgentOutcome(ctx, tx, machineID, report.AgentId, signInStarted); err != nil {
		return err
	}
	if err := s.renewWhenIdle(ctx, tx, machineID, report.AgentId); err != nil {
		return err
	}
	if step, err := idleReleaseOf(ctx, tx, report.AgentId); err != nil {
		return err
	} else if step == idleWaking {
		if err := s.awake(ctx, tx, machineID, report.AgentId, report.StartId); err != nil {
			return err
		}
	}
	if err := s.workerChanged(ctx, tx, report.AgentId, WorkerChange{Kind: WorkerStarted}); err != nil {
		return err
	}
	// A lead that was starting or resumed receives the notices about its workers that waited.
	return s.sendWaitingNotices(ctx, tx, machineID, report.AgentId)
}

// ApplyAgentStartFailed releases an exact start for which no start report has applied.
func (s *Service) ApplyAgentStartFailed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStartFailed) (err error) {
	defer func() {
		if err == nil {
			err = s.advanceHarnessRestarts(ctx, tx, machineID, report.GetAgentId(), false)
		}
	}()

	reason := startFailureReason(report.GetReason())
	if reason == "" || !validLeadReportIDs(report.AgentId, report.StartId, report.RunId) ||
		!validOptionalLeadReportText(report.FirstCommit, 128) {
		return nil
	}
	if reason == "other" && report.GetAdapterRefusal() == "" && report.GetErrorMessage() == agentreports.IdentityUnreadable && report.ObservedSelection == nil {
		reason = "account_unreadable"
	}
	var retryResolution string
	if s.modelPolicy != nil && (reason == "quota_exhausted" || reason == "account_blocked") {
		lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
		if err != nil || lead == nil || lead.runID != nil || !lead.holdsFolder {
			return err
		}
		selection, err := s.modelPolicy.Selection(ctx, tx, report.AgentId, report.StartId)
		if err != nil {
			return err
		}
		if selection != nil {
			if err := s.modelPolicy.RefuseAttempt(ctx, tx, selection.Requested.Id, reason); err != nil {
				return err
			}
			// Releasing the failed start consumes its stop intent.
			stopping, err := Stopping(ctx, tx, machineID, report.AgentId, report.StartId)
			if err != nil {
				return err
			}
			if !stopping {
				retryResolution = selection.Requested.Id
			}
		}
	}
	if err := clearRemovedWorktree(ctx, tx, machineID, report.AgentId, report.StartId, report.WorktreeRemoved); err != nil {
		return err
	}
	if report.ObservedSelection != nil && s.modelPolicy != nil {
		lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
		if err != nil || lead == nil || lead.runID != nil {
			return err
		}
		if err := s.modelPolicy.ObserveStartFailure(ctx, tx, report.AgentId, report.StartId, report.ObservedSelection); err != nil {
			return err
		}
		if err := s.syncModelSelection(ctx, tx, report.AgentId, report.StartId); err != nil {
			return err
		}
	}
	if s.modelPolicy != nil && reason != "quota_exhausted" && reason != "account_blocked" {
		lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
		if err != nil || lead == nil || lead.runID != nil || !lead.holdsFolder {
			return err
		}
		selection, err := s.modelPolicy.Selection(ctx, tx, report.AgentId, report.StartId)
		if err != nil {
			return err
		}
		if selection != nil {
			ended, err := s.modelPolicy.EndAttempt(ctx, tx, selection.Requested.Id)
			if err != nil {
				return err
			}
			if ended && (reason == "worktree_refused" || reason == "account_unreadable" || reason == "account_check_died") && report.ObservedSelection == nil {
				if err = s.modelPolicy.CancelUnworkedStart(ctx, tx, report.AgentId, report.StartId); err != nil {
					return err
				}
			}
		}
	}
	message := cmp.Or(report.GetAdapterRefusal(), report.GetErrorMessage())
	if retryResolution != "" {
		// Another model cannot go on with the conversation of an agent that was idle.
		if step, err := idleReleaseOf(ctx, tx, report.AgentId); err != nil {
			return err
		} else if step == idleWaking {
			if retried, err := s.undoIdleWake(ctx, tx, report.AgentId, report.StartId); err != nil || retried {
				return err
			}
			if _, err := s.modelPolicy.EndAttempt(ctx, tx, retryResolution); err != nil {
				return err
			}
			retryResolution = ""
		}
	}
	releaseCtx := ctx
	pending := WorkerChange{WorkerID: report.AgentId}
	if retryResolution != "" {
		// An account refusal is only final after trying the next eligible
		// account. Keep the board post pending inside this transaction.
		releaseCtx = context.WithValue(ctx, retryStartKey{}, &pending)
	}
	if err := s.applyLeadRelease(releaseCtx, tx, machineID, report.AgentId, report.StartId, reason, report.FirstCommit, true, message); err != nil {
		return err
	}
	if retryResolution != "" {
		if err := s.retryStart(ctx, tx, machineID, report, retryResolution); err != nil {
			return err
		}
		if pending.Kind == WorkerEnded {
			// A continued session has no outstanding request, but reporting
			// a replaced attempt would still interrupt the assignment.
			var same bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE id=$1 AND start_id=$2)", report.AgentId, report.StartId).Scan(&same); err != nil || !same {
				return err
			}
			return s.notifyWorkerChange(ctx, tx, pending)
		}
		return nil
	}
	if report.GetAdapterRefusal() != "" && reason != "account_changed" && reason != "signed_out" {
		return s.describeHarnessAgain(ctx, tx, machineID, report.AgentId)
	}
	return nil
}

func (s *Service) retryStart(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStartFailed, retryResolution string) error {
	if source, _, err := pendingRestore(ctx, tx, report.AgentId); err != nil || source != "" {
		return err
	}
	r, err := s.modelPolicy.RetryAttempt(ctx, tx, retryResolution)
	if errors.Is(err, modelpolicy.ErrAssignment) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.Selection == nil {
		return nil
	}
	_, err = s.resumeLocked(ctx, tx, machineID, report.AgentId, resumeRequest{modelRetry: r})
	if automaticResumeRefused(err) || errors.Is(err, errResumeNotReady) {
		// The replacement could not start. End its reservation without
		// rolling back the machine's report or the original slot release.
		_, err = s.modelPolicy.EndAttempt(ctx, tx, r.Id)
		return err
	}
	return err
}

// describeHarnessAgain asks the machine to describe the agent's harness again after a local
// account check failed, the guard refused the adapter, or the harness refused
// a goal with its authentication error. A description that says signed in is a claim, not proof (issue 1724). The
// new description binds the account that is now signed in, or says that none is
// (docs/specs/2026-12-01-account-usage-design.md, "Rules for reading usage and choosing a
// worker"). A harness that the machine no longer reports is left alone.
func (s *Service) describeHarnessAgain(ctx context.Context, tx *store.Tx, machineID, agentID string) error {
	var harness string
	err := tx.QueryRow(ctx, `
SELECT a.harness FROM agents AS a
WHERE a.id = $1 AND a.machine_id = $2 AND EXISTS (
    SELECT FROM harness_choices AS c WHERE c.machine_id = a.machine_id AND c.harness = a.harness AND c.present)`,
		agentID, machineID).Scan(&harness)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !leadHarness(harness)) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.requestHarnessDescription(ctx, tx, machineID, harness, false)
}

// ApplyTurnEnded closes only the active turn of the bound producer. When a message still waits,
// the oldest one begins the next turn in the same write, and the agent stays working.
func (s *Service) ApplyTurnEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.TurnEnded) (err error) {
	defer func() {
		if err == nil {
			err = s.advanceHarnessRestarts(ctx, tx, machineID, report.GetAgentId(), false)
		}
	}()

	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) ||
		report.Turn == 0 || report.Turn > math.MaxInt64 {
		return nil
	}
	note, valid := turnEndNote(report.Outcome)
	if !valid {
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil || lead == nil || lead.runID == nil || *lead.runID != report.RunId ||
		lead.activeTurn == nil || *lead.activeTurn != int64(report.Turn) {
		return err
	}
	if err := s.observeModelReport(ctx, tx, machineID, report.AgentId, report.StartId, report.RunId, report.ObservedSelection); err != nil {
		return err
	}
	if note != webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED {
		message := report.GetErrorMessage()
		if report.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
			message = ""
		}
		if err := appendLeadNoteWithSubject(ctx, tx, report.AgentId, *lead.activeTurn, note, message, link.UseFeedRefresh(ctx)); err != nil {
			return err
		}
	}
	// A retry allowance resets only on a report that a turn actually ended without a usage limit.
	if report.Outcome != linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT {
		if _, err := tx.Exec(ctx, "DELETE FROM agent_usage_waits WHERE agent_id = $1", report.AgentId); err != nil {
			return err
		}
	}
	if report.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT {
		if err := s.recordAgentOutcome(ctx, tx, machineID, report.AgentId, signInTurnRefused); err != nil {
			return err
		}
		if err := s.describeHarnessAgain(ctx, tx, machineID, report.AgentId); err != nil {
			return err
		}
	}
	request, hidden, err := s.closingTurn(ctx, tx, report.AgentId, *lead.activeTurn)
	if err != nil {
		return err
	}
	if report.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED && !hidden {
		// The answer of this turn becomes the agent's last answer.
		if _, err := tx.Exec(ctx, "UPDATE agents SET last_answer_turn = $2 WHERE id = $1", report.AgentId, *lead.activeTurn); err != nil {
			return err
		}
	}
	if err := recordProjectChatChanges(ctx, tx, report); err != nil {
		return err
	}
	// A program that ran the opening turn had every message that the turn opened with.
	if err := settleOpenedWith(ctx, tx, report.AgentId, report.StartId, *lead.activeTurn, true); err != nil {
		return err
	}
	// The requests of the ended turn stop waiting before a waiting message begins the next turn.
	if err := s.requestTurnEnded(ctx, tx, report.AgentId, report.StartId, *lead.activeTurn); err != nil {
		return err
	}
	if err := s.continueAfterTurn(ctx, tx, report.AgentId, report.StartId, *lead.activeTurn, lead.holdsFolder); err != nil {
		return err
	}
	// An agent that became idle takes a changed secret of its sign-in now (rule 21 of stage 2,
	// part 6). One that a waiting message keeps working takes it after that turn.
	if err := s.renewWhenIdle(ctx, tx, machineID, report.AgentId); err != nil {
		return err
	}
	if request.Asked() {
		if err := s.Closings.TurnEnded(ctx, tx, request.ID, report.Outcome, !hidden); err != nil {
			return err
		}
	}
	// The turn of a closing report is no work, so the lead hears nothing of it.
	if !hidden {
		if err := s.workerChanged(ctx, tx, report.AgentId, WorkerChange{Kind: WorkerTurnEnded, Turn: *lead.activeTurn, Outcome: report.Outcome}); err != nil {
			return err
		}
	}
	// A lead whose turn ended may now receive notices that waited for its earlier messages.
	if err := s.sendWaitingNotices(ctx, tx, machineID, report.AgentId); err != nil || !request.Closes {
		return err
	}
	return s.closeAfterTurn(ctx, tx, machineID, report.AgentId, hidden)
}

// ApplyAgentEnded accepts exact cleanup evidence from the ordered Link stream.
func (s *Service) ApplyAgentEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentEnded) (err error) {
	defer func() {
		if err == nil {
			err = s.advanceHarnessRestarts(ctx, tx, machineID, report.GetAgentId(), false)
		}
	}()

	reason := leadEndReason(report.GetReason())
	if reason == "" || !validLeadReportIDs(report.AgentId, report.StartId, report.RunId) ||
		!validOptionalLeadReportText(report.FirstCommit, 128) {
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil {
		return err
	}
	if lead != nil && lead.runID != nil && *lead.runID != report.RunId {
		c, err := readModeState(ctx, tx, report.AgentId)
		if err != nil {
			return err
		}
		if c.changing() || c.startMode == modeInteractive {
			run, err := machineCurrentRun(ctx, tx, machineID)
			if err != nil || run != report.RunId {
				return err
			}
		}
	}
	if err := clearRemovedWorktree(ctx, tx, machineID, report.AgentId, report.StartId, report.WorktreeRemoved); err != nil {
		return err
	}
	if report.ObservedSelection != nil {
		if err := s.observeModelReport(ctx, tx, machineID, report.AgentId, report.StartId, report.RunId, report.ObservedSelection); err != nil {
			return err
		}
	}
	// The runner reports AgentStarted as soon as the harness took the goal, also when a stop has arrived
	// meanwhile, and it writes no goal after a stop. So a stop that ends a start without that report ends
	// it before any work. An end for another reason, such as a restart of the runner, can lose the report
	// of an agent that worked. A start that reached its limit can have written its goal too.
	// A start that a pause ended begins again with its assignment.
	intent, err := readStopIntent(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil {
		return err
	}
	if s.modelPolicy != nil && lead != nil && lead.runID == nil && lead.holdsFolder && report.Reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED && !intent.paused() {
		if err := s.releaseUnworkedStart(ctx, tx, report.AgentId, report.StartId); err != nil {
			return err
		}
	}
	return s.applyLeadRelease(ctx, tx, machineID, report.AgentId, report.StartId, reason, report.FirstCommit, false, "")
}

// unworkedStartLimit is the longest time from the command of a start to its end that proves that the
// start had not reached its limit on the machine. Both times are the server's.
const unworkedStartLimit = agentreports.StartLimit - 20*time.Second

// releaseUnworkedStart ends the attempt of a start that a stop ended before any work, and releases its
// assignment. A start that came near its limit keeps both.
func (s *Service) releaseUnworkedStart(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	var early bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM link_commands
    WHERE id = $1 AND transaction_timestamp() < created_at + $2::bigint * interval '1 microsecond')`,
		startID, unworkedStartLimit.Microseconds()).Scan(&early); err != nil || !early {
		return err
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agentID, startID)
	if err != nil || selection == nil {
		return err
	}
	if ended, err := s.modelPolicy.EndAttempt(ctx, tx, selection.Requested.GetId()); err != nil || !ended {
		return err
	}
	return s.modelPolicy.CancelUnworkedStart(ctx, tx, agentID, startID)
}

// clearRemovedWorktree forgets the worktree path of an agent whose current start reported that
// the runner removed its worktree. The branch stays, so a resume makes the worktree again on it.
// A report of an earlier start changes nothing, because a later start may have made the worktree
// again at the same path.
func clearRemovedWorktree(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, removed bool) error {
	if !removed {
		return nil
	}
	tag, err := tx.Exec(ctx, `
UPDATE agents SET worktree_path = NULL
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND worktree_path IS NOT NULL`, agentID, machineID, startID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agentID)
}

func (s *Service) applyLeadRelease(ctx context.Context, tx *store.Tx, machineID, agentID, startID, reason string, firstCommit *string, startFailed bool, message string) error {
	intent, err := readStopIntent(ctx, tx, machineID, agentID, startID)
	if err != nil {
		return err
	}
	if intent != nil && intent.unknownStart {
		if err := s.deleteStopIntent(ctx, tx, machineID, agentID, startID); err != nil {
			return err
		}
		// The cleanup of an unknown start may open the start gate that held the automatic resumes.
		return s.resumeMarkedAgentsWhenReady(ctx, tx, machineID)
	}

	lead, err := readLeadForReport(ctx, tx, machineID, agentID, startID)
	if err != nil || lead == nil || !lead.holdsFolder || (startFailed && lead.runID != nil) {
		return err
	}
	if handled, err := s.changeReleased(ctx, tx, machineID, agentID, startID, lead, intent, firstCommit, startFailed, message); err != nil || handled {
		return err
	}
	if !startFailed {
		if handled, err := s.idleProcessEnded(ctx, tx, machineID, agentID, startID, lead, intent); err != nil || handled {
			return err
		}
	}
	if err := s.projects.ReleaseLeadFolder(ctx, tx, agentID, firstCommit); err != nil {
		return err
	}
	if intent != nil {
		if err := s.deleteStopIntent(ctx, tx, machineID, agentID, startID); err != nil {
			return err
		}
	}
	removedSignIn := false
	if intent != nil && intent.ownerRequestedBy != nil {
		removedSignIn = *intent.ownerRequestedBy == stopOwnerSignInRemoved
		// Removal can happen after a stop was queued for the owner or a secret renewal.
		if !removedSignIn && lead.signInID != nil && s.signIns.Name != nil {
			_, found, err := s.signIns.Name(ctx, tx, *lead.signInID)
			if err != nil {
				return err
			}
			removedSignIn = !found
		}
	}
	// The process has released its checkout, but the conversation keeps
	// the exact folder reservation until it resumes or ends permanently.
	keep := intent.paused() && !removedSignIn && (!startFailed || endsPaused(reason))
	if keep && lead.final() {
		if err := tx.QueryRow(ctx, "SELECT resume_mark IS NOT NULL AND failure_reason='paused' FROM agents WHERE id=$1", agentID).Scan(&keep); err != nil {
			return err
		}
	}
	if !keep {
		if err := projects.RemoveFolderHold(ctx, tx, agentID, startID); err != nil {
			return err
		}
		if err := recordLeadFolderNeighbours(ctx, tx, agentID); err != nil {
			return err
		}
	}
	// A start that the new secret of its sign-in ended starts again on its saved conversation
	// (rule 21 of stage 2, part 6).
	if renewing, err := renewalStopping(ctx, tx, agentID); err != nil {
		return err
	} else if renewing && !removedSignIn && !lead.final() && !startFailed && intent != nil {
		return s.finishRenewal(ctx, tx, machineID, agentID, lead.lastTurn)
	}
	if startFailed && !removedSignIn && !lead.final() && intent == nil {
		if replaced, err := renewalOvertaken(ctx, tx, agentID); err != nil {
			return err
		} else if replaced {
			return s.finishRenewal(ctx, tx, machineID, agentID, lead.lastTurn)
		}
	}
	if lead.final() {
		_, err := tx.Exec(ctx, `
UPDATE agents SET holds_folder = false, state_thread_revision = thread_revision WHERE id = $1`, agentID)
		if err != nil {
			return err
		}
		if err := refreshRestoreSource(ctx, tx, agentID); err != nil {
			return err
		}
		if err := s.placesFreed(ctx, tx, machineID); err != nil {
			return err
		}
		if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agentID); err != nil {
			return err
		}
		// An agent that a pause stopped, and that an inventory reported as gone, waits for this release.
		if intent.paused() {
			return s.resumeMarkedAgentsWhenReady(ctx, tx, machineID)
		}
		return nil
	}

	var note webv1.ThreadNoteKind
	state, beforeStart := "failed", lead.runID == nil
	turn := lead.lastTurn
	if lead.activeTurn != nil {
		turn = *lead.activeTurn
	}
	switch {
	case removedSignIn:
		state, reason, beforeStart = "stopped", "", false
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_REMOVED
	case intent.paused() && (!startFailed || endsPaused(reason)):
		reason = pausedReason
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
		if lead.activeTurn != nil {
			note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN
		}
	case !startFailed && intent != nil && intent.ownerRequestedBy != nil:
		state, reason, beforeStart = "stopped", "", false
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
		if lead.activeTurn != nil {
			note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN
		}
	case reason == "runner_restarted":
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_RESTARTED
	case reason == "machine_restarted":
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_MACHINE_RESTARTED
	case reason == "runner_updated":
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_UPDATED
	case startFailed || lead.activeTurn != nil:
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	}
	// An idle task worker with no remaining work has nothing to restart.
	// Finish normally instead of reporting an unavailable model.
	if lead.state == "idle" && reason != pausedReason && resumesByItself(reason) && s.modelPolicy != nil && s.WorkerBoard != nil {
		var finished bool
		if err := tx.QueryRow(ctx, `SELECT
    EXISTS (SELECT FROM model_policy_assignments WHERE agent_id=$1 AND start_id=$2 AND task_id<>'')
    AND NOT EXISTS (SELECT FROM tasks WHERE holder_agent_id=$1 AND state IN ('claimed','blocked'))
    AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id=$1)`, agentID, startID).Scan(&finished); err != nil {
			return err
		}
		if finished {
			state, reason = "stopped", ""
		}
	}
	if note != webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED {
		message = ""
	}
	if err := s.finishLeadState(ctx, tx, agentID, state, reason, beforeStart, false, turn, note, message); err != nil {
		return err
	}
	// Only the report that released this start may act on its account. An old
	// failure can otherwise invalidate the sign-in of a later start.
	if startFailed && (reason == "account_changed" || reason == "account_unreadable") {
		if lead.signInID != nil && lead.signInRevision != nil && s.signIns.RecheckRegistry != nil {
			if handled, err := s.signIns.RecheckRegistry(ctx, tx, s.commands, machineID, *lead.signInID, *lead.signInRevision); err != nil || handled {
				return err
			}
		}
		return s.describeHarnessAgain(ctx, tx, machineID, agentID)
	}
	if startFailed && reason == "signed_out" {
		if err := s.recordAgentOutcome(ctx, tx, machineID, agentID, signInStartRefused); err != nil {
			return err
		}
		return s.describeHarnessAgain(ctx, tx, machineID, agentID)
	}
	if state != "failed" || !resumesByItself(reason) {
		return nil
	}
	// The agent is marked to resume by itself. Before the inventory of the current stream the
	// start gate is closed, and the inventory resumes it. A report that arrives after the
	// inventory, such as a failed handover, resumes it now.
	return s.resumeMarkedAgentsWhenReady(ctx, tx, machineID)
}

// resumesByItself reports whether an agent that failed for the stored reason resumes by itself:
// after a restart of the machine, after a new runner program could not keep it, and after a pause.
func resumesByItself(reason string) bool {
	return reason == "machine_restarted" || reason == "runner_updated" || reason == pausedReason
}

// RunChanged runs when a new runner process of the machine becomes its ready run. It fails no
// agent, because a keeper may have kept the agent's harness session across the restart of the
// runner. The inventory of held starts decides in the write that applies it: it adopts a kept and
// living start into the new run, and fails a living agent whose start is absent. The runner's
// recovery reports the end of a start whose keeper is gone. RunChanged only queues the stops that
// waited for a stream that can receive them.
func (s *Service) RunChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error {
	if change.RunID == change.PreviousRunID {
		return nil
	}
	// Link fences delivery until the promoted stream can receive the command.
	return s.queueApprovedStops(ctx, tx, change.MachineID)
}

// finishLeadState stores an agent's new state and note. When the agent ends, its waiting level
// becomes its stored level, the Requests part closes the start's requests, and the end of a worker
// passes to the registered function.
func (s *Service) finishLeadState(ctx context.Context, tx *store.Tx, agentID, state, reason string, beforeStart, held bool, turn int64, note webv1.ThreadNoteKind, subject string) error {
	if (state == "failed" || state == "stopped") && s.modelPolicy != nil {
		if _, err := s.undoIdleWake(ctx, tx, agentID, ""); err != nil {
			return err
		}
	}
	keepWaiting := false
	if state == "failed" && endsPaused(reason) {
		// The stop of a pause was on its way when the start ended otherwise.
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents a JOIN agent_stop_intents i
    ON i.agent_id = a.id AND i.machine_id = a.machine_id AND i.start_id = a.start_id
    WHERE a.id = $1 AND i.owner_requested_by IN ($2,$3))`, agentID, stopOwnerPaused, stopOwnerUpdate).Scan(&paused); err != nil {
			return err
		}
		if paused {
			reason, subject = pausedReason, ""
			if note == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED {
				note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
			}
		}
	}
	if state == "failed" && reason == "process_ended" && !held && s.modelPolicy != nil {
		var err error
		keepWaiting, err = s.keepCrashMessages(ctx, tx, agentID, beforeStart)
		if err != nil {
			return err
		}
	}
	if state == "stopped" && s.WorkerBoard != nil {
		if err := s.markFinished(ctx, tx, agentID); err != nil {
			return err
		}
	}
	if err := settleLeadState(ctx, tx, agentID, state, reason, beforeStart, held, keepWaiting, turn, note, subject); err != nil {
		return err
	}
	if state != "failed" && state != "stopped" {
		return nil
	}
	if s.FinishPendingImport != nil {
		if err := s.FinishPendingImport(ctx, tx, agentID); err != nil {
			return err
		}
	}
	if err := s.startEnded(ctx, tx, agentID, state, reason); err != nil {
		return err
	}
	if err := s.closingEnded(ctx, tx, agentID, state); err != nil {
		return err
	}
	if s.Workflows != nil {
		// The run shows at its step that the agent ended.
		if err := s.Workflows.AgentChanged(ctx, tx, agentID); err != nil {
			return err
		}
	}
	return s.workerChanged(ctx, tx, agentID, WorkerChange{Kind: WorkerEnded, Turn: turn, State: state, FailureReason: reason})
}

// settleLeadState stores an agent's new state and note without passing a worker's end on. A
// failure of a restart, "runner restarted", "start interrupted", "machine restarted" or "runner
// updated", marks the time of the loss, which a resume clears. A failure that resumes by itself
// also marks the agent to be resumed: with a turn when a turn was active, a message waited or the
// start never began, and without a turn otherwise. A message that waits for its account's reset
// does not count, because the resume keeps it held (issue 134). A resume without a turn that never
// began is marked without a turn again, because its agent was idle in its saved session. Its
// waiting messages then stay, so that the automatic resume sends them again.
//
// keepWaiting leaves the queue to credential renewal or the crash watch. Each must
// settle the remaining messages if the replacement cannot take them.
func settleLeadState(ctx context.Context, tx *store.Tx, agentID, state, reason string, beforeStart, held, keepWaiting bool, turn int64, note webv1.ThreadNoteKind, subject string) error {
	refresh := link.UseFeedRefresh(ctx)
	marked := state == "failed" && resumesByItself(reason)
	if state == "failed" {
		if err := keepUnreadPrompt(ctx, tx, agentID); err != nil {
			return err
		}
	}
	if state == "failed" || state == "stopped" {
		var terminalID *string
		if err := tx.QueryRow(ctx, "SELECT terminal_id FROM agents WHERE id = $1", agentID).Scan(&terminalID); err != nil {
			return err
		}
		if terminalID != nil {
			if err := terminals.EndAgent(ctx, tx, *terminalID, agentID, false); err != nil {
				return err
			}
		}
		// A stopped or failed agent waits at no dialog (issue 1931).
		if _, err := tx.Exec(ctx, "UPDATE agents SET "+clearTerminalDialog+" WHERE id = $1 AND terminal_waiting_since IS NOT NULL", agentID); err != nil {
			return err
		}
	}
	if (state == "failed" || state == "stopped") && !marked && !keepWaiting {
		if reason == "process_ended" {
			if err := settleExhaustedMessages(ctx, tx, agentID); err != nil {
				return err
			}
		}
		if err := withholdWaitingMessages(ctx, tx, agentID, state == "stopped"); err != nil {
			return err
		}
	}
	if note != webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED {
		if beforeStart {
			if err := tx.QueryRow(ctx, "SELECT start_turn FROM agents WHERE id = $1", agentID).Scan(&turn); err != nil {
				return err
			}
		}
		if err := appendLeadNoteWithSubject(ctx, tx, agentID, turn, note, subject, refresh); err != nil {
			return err
		}
	}
	// The mark reads the active turn as it was before this write.
	_, err := tx.Exec(ctx, `
UPDATE agents SET state = $2, failure_reason = NULLIF($3, ''), failure_before_start = $4,
    idle_since = CASE WHEN chat_id IS NULL AND $2 = 'idle' THEN clock_timestamp() END,
    chat_idle_since = CASE WHEN chat_id IS NOT NULL AND $2 = 'idle' THEN clock_timestamp() END,
    holds_folder = $5, active_turn = NULL, state_thread_revision = thread_revision,
    start_without_turn = false,
    run_mode_change = CASE WHEN $2 IN ('failed', 'stopped') AND handoff_mode IS NOT NULL AND run_mode_change = 2 THEN 1 ELSE run_mode_change END,
    handoff_mode = CASE WHEN $2 IN ('failed', 'stopped') THEN NULL ELSE handoff_mode END,
    handoff_stop_id = CASE WHEN $2 IN ('failed', 'stopped') THEN NULL ELSE handoff_stop_id END,
    handoff_closing = CASE WHEN $2 IN ('failed', 'stopped') THEN false ELSE handoff_closing END,
    handoff_replacement = CASE WHEN $2 IN ('failed', 'stopped') THEN false ELSE handoff_replacement END,
    idle_previous_start = CASE WHEN $2 IN ('failed', 'stopped') AND idle_release='waking' THEN NULL ELSE idle_previous_start END,
    idle_release = CASE WHEN $2 IN ('failed', 'stopped') THEN NULL ELSE idle_release END,
    idle_stop_id = CASE WHEN $2 IN ('failed', 'stopped') THEN NULL ELSE idle_stop_id END,
    idle_next = CASE WHEN $2 IN ('failed', 'stopped') THEN NULL ELSE idle_next END,
    lost_at = CASE WHEN $2 = 'failed' AND $3 IN ('runner_restarted', 'start_interrupted', 'machine_restarted', 'runner_updated')
        THEN transaction_timestamp() ELSE lost_at END,
    resume_mark = CASE
        WHEN NOT $6 THEN NULL
        WHEN active_turn IS NULL AND (NOT $4 OR start_without_turn) AND session_id IS NOT NULL
            AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND NOT (usage_held AND NOT dispatched))
            THEN 'without_turn'
        ELSE 'with_turn'
    END
WHERE id = $1`, agentID, state, reason, beforeStart, held, marked)
	if err != nil {
		return err
	}
	if !held && (state == "failed" || state == "stopped") {
		if err := refreshRestoreSource(ctx, tx, agentID); err != nil {
			return err
		}
	}
	if state == "failed" || state == "stopped" {
		if err := recordLedTeam(ctx, tx, agentID); err != nil {
			return err
		}
		if err := recordPauseCount(ctx, tx, agentID); err != nil {
			return err
		}
	}
	return recordLeadReference(tx, refresh, "agents", "", agentID)
}

// markFinished checks a stopped agent's work before publishing either watch.
func (s *Service) markFinished(ctx context.Context, tx *store.Tx, agentID string) error {
	var team bool
	err := tx.QueryRow(ctx, `UPDATE agents SET finished_start = CASE WHEN `+workDone+` THEN start_id END
        WHERE id=$1 RETURNING role='team_lead' AND finished_start IS NOT NULL`, agentID).Scan(&team)
	if err != nil || !team {
		return err
	}
	// The board cannot see an outstanding question or a drawing still in progress.
	rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE id=$1 OR started_by_agent_id=$1", agentID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if waits, err := s.teamWaits(ctx, tx, ids); err != nil || !waits {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET finished_start=NULL WHERE id=$1", agentID)
	return err
}

// workDone is the SQL condition that an agent, a row of the table agents, that stops has done its work: a
// team lead whose sprints are done or wait only for their review, and a worker that filed a result
// or handed in its report and holds no task. An agent that a person stopped is stopped.
const workDone = `agents.owner_stopped_start IS DISTINCT FROM agents.start_id AND CASE
    WHEN agents.role = 'team_lead' THEN EXISTS (SELECT 1 FROM teams tm WHERE tm.id = agents.id AND cardinality(tm.sprint_ids) > 0
        ` + teamWorkClosed + noOpenTeamPost + `
        AND NOT EXISTS (SELECT 1 FROM sprints s WHERE s.id = ANY (tm.sprint_ids) AND s.phase_id <> 'done'
            AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.sprint_id = s.id AND t.state = 'done')))
    WHEN agents.role = 'explorer' THEN EXISTS (SELECT 1 FROM import_discovery d WHERE d.worker_id = agents.id AND d.state = 'reported')
    WHEN agents.role IN ('builder', 'test_writer', 'reviewer') THEN NOT EXISTS (SELECT 1 FROM tasks t WHERE t.holder_agent_id = agents.id)
        AND (EXISTS (SELECT 1 FROM worker_retirements r WHERE r.agent_id = agents.id)
            OR EXISTS (SELECT 1 FROM task_events e WHERE e.agent_id = agents.id AND e.kind = 5 AND e.outcome = 1))
    ELSE false END`

// recordLedTeam publishes the team of a team lead, whose shown state depends on its lead.
func recordLedTeam(ctx context.Context, tx *store.Tx, agentID string) error {
	var project string
	err := tx.QueryRow(ctx, "SELECT project_id FROM agents WHERE id = $1 AND role = 'team_lead'", agentID).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "teams", Scope: project, Key: agentID, Change: store.Saved})
}

func appendLeadNote(ctx context.Context, tx *store.Tx, agentID string, turn int64, note webv1.ThreadNoteKind, refresh bool) error {
	return appendLeadNoteWithSubject(ctx, tx, agentID, turn, note, "", refresh)
}

func appendLeadNoteWithSubject(ctx context.Context, tx *store.Tx, agentID string, turn int64, note webv1.ThreadNoteKind, subject string, refresh bool) error {
	var number, revision int64
	err := tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING id, last_item_number, thread_revision
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, note_kind, note_subject)
SELECT id, last_item_number, $2, transaction_timestamp(), thread_revision, 'note', $3, NULLIF($4, '') FROM next
RETURNING number, revision`, agentID, turn, int32(note), subject).Scan(&number, &revision)
	if err != nil {
		return err
	}
	key := strconv.FormatInt(number, 10) + "/" + strconv.FormatInt(revision, 10)
	return recordLeadReference(tx, refresh, "agent_thread", agentID, key)
}

func recordLeadReference(tx *store.Tx, refresh bool, topic, scope, key string) error {
	if refresh {
		scope, key = "", leadRefreshKey
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Scope: scope, Key: key, Change: store.Saved})
}

func validLeadReportIDs(agentID, startID, runID string) bool {
	return leadReportID.MatchString(agentID) && leadReportID.MatchString(startID) && leadReportID.MatchString(runID)
}

func validLeadReportText(text string, limit int) bool {
	return text != "" && len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func validOptionalLeadReportText(text *string, limit int) bool {
	return text == nil || validLeadReportText(*text, limit)
}

func startFailureReason(reason linkv1.AgentReportReason) string {
	switch reason {
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED:
		return "quota_exhausted"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_BLOCKED:
		return "account_blocked"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING:
		return "adapter_missing"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED:
		return "start_report_refused"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT:
		return "signed_out"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED:
		return "choice_refused"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT:
		return "start_timed_out"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING:
		return "folder_missing"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED:
		return "folder_changed"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED:
		return "process_ended"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING:
		return "session_missing"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING:
		return "instructions_missing"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED:
		// A worker's or a work project lead's worktree could not be made. Without this case the
		// report was dropped, and the agent stayed starting until the sweep.
		return "worktree_refused"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED:
		// The identity check found another account.
		return "account_changed"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED:
		// The harness did not start or died during the identity check, which found no account.
		return "account_check_died"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED:
		// The machine restarted before the start finished. The agent resumes by itself.
		return "machine_restarted"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE:
		// The machine's sandbox did not pass its probe, or a harness's own sandbox does not start
		// inside it at the start's level. The watch publishes it as
		// AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE. Stage 2, part 12.
		return "isolation_unavailable"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT:
		// The memory limit of the machine's agents ended the harness. Stage 2, part 12.
		return "memory_limit"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER:
		return "other"
	default:
		return ""
	}
}

func leadEndReason(reason linkv1.AgentReportReason) string {
	switch reason {
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING:
		return "adapter_missing"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED:
		return "start_report_refused"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED:
		return "folder_changed"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT:
		return "signed_out"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED:
		return "process_ended"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED:
		return "cancel_ignored"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED:
		return "runner_restarted"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED:
		// The machine restarted under the agent. The agent resumes by itself.
		return "machine_restarted"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED:
		// A new runner program could not keep the agent. The agent resumes by itself.
		return "runner_updated"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT:
		// The memory limit of the machine's agents ended the harness. Stage 2, part 12.
		return "memory_limit"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER:
		return "other"
	default:
		return ""
	}
}

func turnEndNote(outcome linkv1.TurnOutcome) (webv1.ThreadNoteKind, bool) {
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED, true
	case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED, true
	case linkv1.TurnOutcome_TURN_OUTCOME_REFUSED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_REFUSED, true
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_NO_USAGE_LEFT, true
	case linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGNED_OUT, true
	case linkv1.TurnOutcome_TURN_OUTCOME_FAILED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_TURN_FAILED, true
	default:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED, false
	}
}

// recordStartRoots records the root commits of the attached folder that a start opened, directly or
// as the source of its worktree, in the folder's row and the repository's row together, when the
// server knew none for the folder or they share a root with the stored ones (issue 2033, rule 3). The
// runner opened the folder under the same rule, so a start whose roots share none with the stored
// ones never reports them.
func recordStartRoots(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarted) error {
	if len(report.RootCommits) == 0 {
		return nil
	}
	var folderID string
	err := tx.QueryRow(ctx, `
SELECT f.id FROM agents a JOIN projects p ON p.id = a.project_id
JOIN repository_folders f ON f.id = coalesce(a.checkout_folder_id, p.folder_id)
    AND f.machine_id = a.machine_id AND f.repository_id = p.repository_id
WHERE a.id = $1 AND a.machine_id = $2`, report.AgentId, machineID).Scan(&folderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// A folder whose roots changed after the start opened it keeps its saved roots.
	if err := foldertarget.RecordRoots(ctx, tx, folderID, report.RootCommits); !errors.Is(err, foldertarget.ErrDisjoint) {
		return err
	}
	return nil
}

func (s *Service) observeModelReport(ctx context.Context, tx *store.Tx, machine, agent, start, run string, o *webv1.ModelObservedSelection) error {
	if s.modelPolicy == nil {
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machine, agent, start)
	if err != nil || lead == nil || lead.runID == nil || *lead.runID != run {
		return err
	}
	if err = s.modelPolicy.Observe(ctx, tx, agent, start, o); err != nil {
		return err
	}
	return s.syncModelSelection(ctx, tx, agent, start)
}
