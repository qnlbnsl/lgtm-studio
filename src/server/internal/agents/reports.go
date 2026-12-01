package agents

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const leadRefreshKey = "!refresh"

var leadReportID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type leadReportState struct {
	state       string
	runID       *string
	activeTurn  *int64
	lastTurn    int64
	holdsFolder bool
}

func (lead *leadReportState) final() bool {
	return lead.state == "failed" || lead.state == "stopped"
}

func readLeadForReport(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (*leadReportState, error) {
	var lead leadReportState
	err := tx.QueryRow(ctx, `
SELECT state, run_id, active_turn, last_turn, holds_folder FROM agents
WHERE machine_id = $1 AND id = $2 AND start_id = $3`, machineID, agentID, startID).
		Scan(&lead.state, &lead.runID, &lead.activeTurn, &lead.lastTurn, &lead.holdsFolder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &lead, nil
}

// ApplyAgentStarted binds the producer once, inside the machine-locked report write.
func (s *Service) ApplyAgentStarted(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarted) error {
	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) ||
		!validLeadReportText(report.GetSessionId(), 256) ||
		!validOptionalLeadReportText(report.CheckedOutBranch, 1024) ||
		!validOptionalLeadReportText(report.ModelId, 128) ||
		!validOptionalLeadReportText(report.EffortId, 128) ||
		!validOptionalLeadReportText(report.ModeId, 128) ||
		!validOptionalLeadReportText(report.WorktreePath, 8192) {
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil || lead == nil || lead.runID != nil {
		return err
	}
	if lead.final() {
		// The opening turn already has a saved user item. The run lets late output match it.
		_, err := tx.Exec(ctx, "UPDATE agents SET run_id = $2 WHERE id = $1", report.AgentId, report.RunId)
		return err
	}
	if lead.state != "starting" {
		return nil
	}

	_, err = tx.Exec(ctx, `
UPDATE agents SET run_id = $2, session_id = $3, model_id = $4, effort_id = $5, mode_id = $6,
    started_at = clock_timestamp(), state = 'working', active_turn = start_turn,
    state_thread_revision = thread_revision,
    -- A worker with a branch keeps the worktree that its first start made; a resume reports none.
    worktree_path = CASE WHEN branch IS NULL THEN NULL ELSE coalesce($7, worktree_path) END
WHERE id = $1`, report.AgentId, report.RunId, report.SessionId, report.ModelId, report.EffortId, report.ModeId,
		report.WorktreePath)
	if err != nil {
		return err
	}
	if err := s.projects.RecordLeadBranch(ctx, tx, report.AgentId, report.CheckedOutBranch); err != nil {
		return err
	}
	if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.AgentId); err != nil {
		return err
	}
	// A lead that was starting or resumed receives the notices about its workers that waited.
	return s.sendWaitingNotices(ctx, tx, machineID, report.AgentId)
}

// ApplyAgentStartFailed releases an exact start for which no start report has applied.
func (s *Service) ApplyAgentStartFailed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStartFailed) error {
	reason := startFailureReason(report.GetReason())
	if reason == "" || !validLeadReportIDs(report.AgentId, report.StartId, report.RunId) ||
		!validOptionalLeadReportText(report.FirstCommit, 128) {
		return nil
	}
	if err := clearRemovedWorktree(ctx, tx, machineID, report.AgentId, report.StartId, report.WorktreeRemoved); err != nil {
		return err
	}
	return s.applyLeadRelease(ctx, tx, machineID, report.AgentId, report.StartId, reason, report.FirstCommit, true)
}

// ApplyTurnEnded closes only the active turn of the bound producer. When a message still waits,
// the oldest one begins the next turn in the same write, and the agent stays working.
func (s *Service) ApplyTurnEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.TurnEnded) error {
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
	if note != webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED {
		if err := appendLeadNote(ctx, tx, report.AgentId, *lead.activeTurn, note, link.UseFeedRefresh(ctx)); err != nil {
			return err
		}
	}
	if report.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		// The answer of this turn becomes the agent's last answer.
		if _, err := tx.Exec(ctx, "UPDATE agents SET last_answer_turn = $2 WHERE id = $1", report.AgentId, *lead.activeTurn); err != nil {
			return err
		}
	}
	if err := s.continueAfterTurn(ctx, tx, report.AgentId, report.StartId, *lead.activeTurn, lead.holdsFolder); err != nil {
		return err
	}
	if err := s.workerChanged(ctx, tx, report.AgentId, WorkerChange{Kind: WorkerTurnEnded, Turn: *lead.activeTurn, Outcome: report.Outcome}); err != nil {
		return err
	}
	// A lead whose turn ended may now receive notices that waited for its earlier messages.
	return s.sendWaitingNotices(ctx, tx, machineID, report.AgentId)
}

// ApplyAgentEnded accepts exact cleanup evidence from the ordered Link stream.
func (s *Service) ApplyAgentEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentEnded) error {
	reason := leadEndReason(report.GetReason())
	if reason == "" || !validLeadReportIDs(report.AgentId, report.StartId, report.RunId) ||
		!validOptionalLeadReportText(report.FirstCommit, 128) {
		return nil
	}
	if err := clearRemovedWorktree(ctx, tx, machineID, report.AgentId, report.StartId, report.WorktreeRemoved); err != nil {
		return err
	}
	return s.applyLeadRelease(ctx, tx, machineID, report.AgentId, report.StartId, reason, report.FirstCommit, false)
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

func (s *Service) applyLeadRelease(ctx context.Context, tx *store.Tx, machineID, agentID, startID, reason string, firstCommit *string, startFailed bool) error {
	intent, err := readStopIntent(ctx, tx, machineID, agentID, startID)
	if err != nil {
		return err
	}
	if intent != nil && intent.unknownStart {
		return s.deleteStopIntent(ctx, tx, machineID, agentID, startID)
	}

	lead, err := readLeadForReport(ctx, tx, machineID, agentID, startID)
	if err != nil || lead == nil || !lead.holdsFolder || (startFailed && lead.runID != nil) {
		return err
	}
	if err := s.projects.ReleaseLeadFolder(ctx, tx, agentID, firstCommit); err != nil {
		return err
	}
	if err := projects.RemoveFolderHold(ctx, tx, agentID, startID); err != nil {
		return err
	}
	if err := recordLeadFolderNeighbours(ctx, tx, agentID); err != nil {
		return err
	}
	if intent != nil {
		if err := s.deleteStopIntent(ctx, tx, machineID, agentID, startID); err != nil {
			return err
		}
	}
	if lead.final() {
		_, err := tx.Exec(ctx, `
UPDATE agents SET holds_folder = false, state_thread_revision = thread_revision WHERE id = $1`, agentID)
		if err != nil {
			return err
		}
		return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agentID)
	}

	var note webv1.ThreadNoteKind
	state, beforeStart := "failed", lead.runID == nil
	turn := lead.lastTurn
	if lead.activeTurn != nil {
		turn = *lead.activeTurn
	}
	switch {
	case !startFailed && intent != nil && intent.ownerRequestedBy != nil:
		state, reason, beforeStart = "stopped", "", false
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
		if lead.activeTurn != nil {
			note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN
		}
	case reason == "client_restarted":
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_CLIENT_RESTARTED
	case startFailed || lead.activeTurn != nil:
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	}
	return s.finishLeadState(ctx, tx, agentID, state, reason, beforeStart, false, turn, note)
}

// RunChanged fails live leads bound to older producers and preserves their holds for cleanup.
// It fails every lost agent of the machine first, and only then passes the changes of the workers
// on, so a notice about a worker always finds its lead final and waits for the lead's resume.
func (s *Service) RunChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error {
	if change.RunID == change.PreviousRunID {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT id, start_id, COALESCE(active_turn, last_turn) AS turn, holds_folder
FROM agents
WHERE machine_id = $1 AND run_id <> $2 AND start_id IS NOT NULL AND state IN ('working', 'idle')
ORDER BY id`, change.MachineID, change.RunID)
	if err != nil {
		return err
	}
	type restartedLead struct {
		ID, StartID string
		Turn        int64
		HoldsFolder bool
	}
	leads, err := pgx.CollectRows(rows, pgx.RowToStructByPos[restartedLead])
	if err != nil {
		return err
	}
	for _, lead := range leads {
		if err := settleLeadState(ctx, tx, lead.ID, "failed", "client_restarted", false, lead.HoldsFolder, lead.Turn,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_CLIENT_RESTARTED); err != nil {
			return err
		}
		if lead.HoldsFolder {
			if err := s.putStopIntent(ctx, tx, change.MachineID, lead.ID, lead.StartID, false, nil, time.Now()); err != nil {
				return err
			}
		}
	}
	for _, lead := range leads {
		if err := s.workerChanged(ctx, tx, lead.ID, WorkerChange{Kind: WorkerEnded, Turn: lead.Turn, State: "failed",
			FailureReason: "client_restarted"}); err != nil {
			return err
		}
	}
	// Link fences delivery until the promoted stream can receive the command.
	return s.queueApprovedStops(ctx, tx, change.MachineID)
}

// finishLeadState stores an agent's new state and note, and passes the end of a worker to the
// registered function.
func (s *Service) finishLeadState(ctx context.Context, tx *store.Tx, agentID, state, reason string, beforeStart, held bool, turn int64, note webv1.ThreadNoteKind) error {
	if err := settleLeadState(ctx, tx, agentID, state, reason, beforeStart, held, turn, note); err != nil {
		return err
	}
	if state != "failed" && state != "stopped" {
		return nil
	}
	return s.workerChanged(ctx, tx, agentID, WorkerChange{Kind: WorkerEnded, Turn: turn, State: state, FailureReason: reason})
}

// settleLeadState stores an agent's new state and note without passing a worker's end on. A
// failure of a restart of the client, "client restarted" or "start interrupted", marks the time of
// the loss, which a resume clears.
func settleLeadState(ctx context.Context, tx *store.Tx, agentID, state, reason string, beforeStart, held bool, turn int64, note webv1.ThreadNoteKind) error {
	refresh := link.UseFeedRefresh(ctx)
	if state == "failed" || state == "stopped" {
		if err := withholdWaitingMessages(ctx, tx, agentID); err != nil {
			return err
		}
	}
	if note != webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED {
		if beforeStart {
			if err := tx.QueryRow(ctx, "SELECT start_turn FROM agents WHERE id = $1", agentID).Scan(&turn); err != nil {
				return err
			}
		}
		if err := appendLeadNote(ctx, tx, agentID, turn, note, refresh); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `
UPDATE agents SET state = $2, failure_reason = NULLIF($3, ''), failure_before_start = $4,
    holds_folder = $5, active_turn = NULL, state_thread_revision = thread_revision,
    lost_at = CASE WHEN $2 = 'failed' AND $3 IN ('client_restarted', 'start_interrupted')
        THEN transaction_timestamp() ELSE lost_at END
WHERE id = $1`, agentID, state, reason, beforeStart, held)
	if err != nil {
		return err
	}
	return recordLeadReference(tx, refresh, "agents", "", agentID)
}

func appendLeadNote(ctx context.Context, tx *store.Tx, agentID string, turn int64, note webv1.ThreadNoteKind, refresh bool) error {
	var number, revision int64
	err := tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING id, last_item_number, thread_revision
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, note_kind)
SELECT id, last_item_number, $2, transaction_timestamp(), thread_revision, 'note', $3 FROM next
RETURNING number, revision`, agentID, turn, int32(note)).Scan(&number, &revision)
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
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING:
		return "adapter_missing"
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
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED:
		return "folder_changed"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT:
		return "signed_out"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED:
		return "process_ended"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED:
		return "cancel_ignored"
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_RESTARTED:
		return "client_restarted"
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
