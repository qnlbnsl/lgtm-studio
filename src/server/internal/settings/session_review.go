package settings

import (
	"context"
	"crypto/sha256"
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
	// Deliberate cancellation has no failure to reconcile.
	if outcome == linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		return nil
	}
	var enabled bool
	if err := tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id = 1").Scan(&enabled); err != nil || !enabled {
		return err
	}
	r := &v1.AddSessionReportRequest{AgentId: agentID, Outcome: "Agent failed"}
	var session, source string
	if err := tx.QueryRow(ctx, `
SELECT coalesce(a.project_id, ''), coalesce(p.repository_id,''), coalesce(a.session_id, a.start_id, ''), coalesce(b.agent_id, '')
FROM agents a LEFT JOIN projects p ON p.id=a.project_id
LEFT JOIN native_session_restores r ON r.agent_id = a.id
LEFT JOIN native_session_backups b ON b.id = r.backup_id AND b.transferred AND b.session_id = a.session_id
WHERE a.id = $1`, agentID).Scan(&r.ProjectId, &r.RepositoryId, &session, &source); err != nil {
		return err
	}
	var fingerprint []byte
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		r.Outcome = "Turn completed"
		digest := sha256.Sum256([]byte(agentID + "\x00" + session))
		// Follow confirmed transfers back to the original fingerprint. Older
		// servers may already have recorded a success at an intermediate agent.
		for source != "" {
			var recorded bool
			var parent string
			if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM session_reports WHERE success_session = $1),
       coalesce((SELECT b.agent_id FROM native_session_restores r
                 JOIN native_session_backups b ON b.id = r.backup_id
                 WHERE r.agent_id = $2 AND b.transferred AND b.session_id = $3), '')`,
				digest[:], source, session).Scan(&recorded, &parent); err != nil || recorded {
				return err
			}
			digest = sha256.Sum256([]byte(source + "\x00" + session))
			source = parent
		}
		fingerprint = digest[:]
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
		r.Category = "reliability"
	}
	return insertReport(ctx, tx, r, true, fingerprint)
}

func preventionFor(reason string) (string, string) {
	switch reason {
	case "signed_out", "account_changed", "account_unreadable", "account_blocked":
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
	case "session_missing", "machine_restarted", "runner_restarted", "runner_updated", "start_interrupted":
		return "The agent session was interrupted.", "Save a checkpoint before long steps and verify the session can resume after an interruption."
	case "start_timed_out", "cancel_ignored", "process_ended", "account_check_died":
		return "The harness stopped responding or ended unexpectedly.", "Add a readiness check and record a recovery step before retrying the harness."
	case "isolation_unavailable":
		return "The machine could not provide the requested isolation.", "Check the required isolation on the selected machine before assignment."
	default:
		return "The agent reported a failure.", "Record the failed step and its expected result in the skill before retrying."
	}
}

func (s *Service) ReviewSessionReports(ctx context.Context, req *connect.Request[v1.ReviewSessionReportsRequest]) (*connect.Response[v1.ReviewSessionReportsResponse], error) {
	err := s.changeReports(ctx, req.Header(), lgtmv1connect.SettingsServiceReviewSessionReportsProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		if err := reviewReports(ctx, tx, false); err != nil {
			return err
		}
		tx.AfterCommit(s.wakeReview)
		return nil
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
UPDATE session_report_settings SET last_review_at = $1, review_number = review_number + 1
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
	tag, err = tx.Exec(ctx, `
UPDATE session_reports SET reviewed = true,
 model_pending = (SELECT review_runner_id<>'' FROM session_report_settings WHERE id=1) AND (improvement<>'' OR what_went_wrong<>'' OR prevention<>''),
 review_number = (SELECT review_number FROM session_report_settings WHERE id = 1), proposal = CASE
    WHEN improvement <> '' THEN improvement
    WHEN prevention <> '' THEN 'Add a prevention step to the workflow. ' || prevention
    WHEN what_went_wrong <> '' THEN 'Add a regression check to the skill. ' || what_went_wrong
    ELSE NULL END
WHERE NOT reviewed`)
	if err != nil {
		return err
	}
	if !scheduled {
		// An explicit review can pick up older open lessons after the owner
		// opts in or retry a failed batch. Never revisit a decided action.
		if _, err := tx.Exec(ctx, `UPDATE session_reports SET model_pending=true
 WHERE proposal IS NOT NULL AND NOT approved AND NOT synthesized AND NOT model_pending
 AND (SELECT review_runner_id<>'' AND model_review_state<>'queued' FROM session_report_settings WHERE id=1)`); err != nil {
			return err
		}
	}
	if tag.RowsAffected() > 0 {
		// Only the previous heads and the new evidence compete for the head
		// position. A page read can then seek directly into the partial index.
		_, err = tx.Exec(ctx, `
UPDATE session_reports SET suggestion_head = id IN (
    SELECT id FROM (
        SELECT id, row_number() OVER (PARTITION BY repository_id,approved,category,lower(proposal) ORDER BY review_number DESC, created_at DESC, id DESC) AS position
        FROM session_reports WHERE proposal IS NOT NULL AND
            (suggestion_head OR review_number = (SELECT review_number FROM session_report_settings WHERE id = 1))
    ) AS grouped WHERE position = 1
)
WHERE proposal IS NOT NULL AND (suggestion_head OR review_number = (SELECT review_number FROM session_report_settings WHERE id = 1))`)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE session_report_settings SET model_review_state='queued' WHERE id=1 AND review_runner_id<>'' AND EXISTS(SELECT 1 FROM session_reports WHERE model_pending)`)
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
		if err == nil {
			s.runModelReviews(ctx, report)
		}
		select {
		case <-s.reviewWake:
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
