package settings

import (
	"context"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RecordAgentOutcome runs in the transaction accepting the outcome. Only typed
// outcomes and known reason codes influence the text. A turn's prompt, response,
// diagnostics and machine paths never enter this recording path.
func RecordAgentOutcome(ctx context.Context, tx *store.Tx, agentID string, outcome linkv1.TurnOutcome, reason string) error {
	var enabled bool
	if err := tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id = 1").Scan(&enabled); err != nil || !enabled {
		return err
	}
	r := &v1.AddSessionReportRequest{AgentId: agentID, Outcome: "Agent failed"}
	if err := tx.QueryRow(ctx, "SELECT coalesce(project_id, '') FROM agents WHERE id = $1", agentID).Scan(&r.ProjectId); err != nil {
		return err
	}
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		r.Outcome = "Turn completed"
	case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED:
		r.Outcome = "Turn cancelled"
	case linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT:
		r.Outcome, reason = "Turn interrupted", "signed_out"
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		r.Outcome, reason = "Turn interrupted", "quota_exhausted"
	case linkv1.TurnOutcome_TURN_OUTCOME_REFUSED:
		r.Outcome, reason = "Turn refused", "choice_refused"
	case linkv1.TurnOutcome_TURN_OUTCOME_FAILED:
		r.Outcome, reason = "Turn failed", "other"
	}
	if reason != "" {
		r.WhatWentWrong, r.Prevention = preventionFor(reason)
	}
	return insertReport(ctx, tx, r, true)
}

func preventionFor(reason string) (string, string) {
	switch reason {
	case "signed_out", "account_changed", "account_blocked":
		return "The harness could not use the selected account.", "Verify the selected account on the target machine before starting work."
	case "quota_exhausted":
		return "The provider usage limit interrupted work.", "Check remaining account capacity before launching a batch and queue work until capacity returns."
	case "folder_missing", "folder_changed", "worktree_refused":
		return "The required checkout was unavailable.", "Verify the repository folder and worktree availability before assigning an agent."
	case "adapter_missing", "instructions_missing", "start_report_refused":
		return "The agent setup was unavailable or mismatched.", "Check the adapter and verify required skills and instructions before launch."
	case "memory_limit":
		return "The agent reached its memory limit.", "Split memory-intensive steps into smaller jobs and limit parallelism."
	case "choice_refused":
		return "The harness refused the operation.", "Verify the model, effort and required capabilities before dispatch."
	case "session_missing", "machine_restarted", "client_restarted", "client_updated", "start_interrupted":
		return "The agent session was interrupted.", "Save a checkpoint before long steps and verify the session can resume after an interruption."
	case "start_timed_out", "cancel_ignored", "process_ended":
		return "The harness stopped responding or ended unexpectedly.", "Add a readiness check and record a recovery step before retrying the harness."
	case "isolation_unavailable":
		return "The machine could not provide the requested isolation.", "Check the required isolation on the selected machine before assignment."
	default:
		return "The agent reported a failure.", "Record the failed step and its expected result in the skill before retrying."
	}
}

func (s *Service) ReviewSessionReports(ctx context.Context, req *connect.Request[v1.ReviewSessionReportsRequest]) (*connect.Response[v1.ReviewSessionReportsResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceReviewSessionReportsProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		return reviewReports(ctx, tx, false)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.ReviewSessionReportsResponse{}), nil
}

// Claim the review before deriving proposals so only one server performs a
// scheduled review. Never revive dismissed evidence on a later pass.
func reviewReports(ctx context.Context, tx *store.Tx, scheduled bool) error {
	now := time.Now().UTC()
	tag, err := tx.Exec(ctx, `
UPDATE session_report_settings SET last_review_at = $1
WHERE id = 1 AND enabled AND (NOT $2 OR (automatic_review AND (last_review_at IS NULL OR last_review_at <= $3)))`,
		now, scheduled, now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if scheduled {
			return nil
		}
		return errReportsDisabled
	}
	_, err = tx.Exec(ctx, `
UPDATE session_reports SET reviewed = true, proposal = CASE
    WHEN improvement <> '' THEN improvement
    WHEN prevention <> '' THEN 'Add a prevention step to the workflow. ' || prevention
    WHEN what_went_wrong <> '' THEN 'Add a regression check to the skill. ' || what_went_wrong
    ELSE NULL END
WHERE NOT reviewed`)
	return err
}

// RunReportReviews catches up on restart and checks for a due daily review hourly.
func (s *Service) RunReportReviews(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return reviewReports(ctx, tx, true) })
		if err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
