package mockups

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	leadReviewRetries = 2
	ownerReviewRetry  = "Only the owner can retry delivery for this candidate. The lead has used both reviewer retries."
)

// Charge a batch once, before scheduling. Capacity waits can resume that
// same batch without charging again. A previous manifest keeps its budget
// even after another candidate has occupied the project's review slot.
func reserveReviewBatch(ctx context.Context, tx *store.Tx, project, manifest string, first bool) (string, error) {
	if first {
		tag, err := tx.Exec(ctx, `INSERT INTO import_review_attempts(project_id,manifest)
 VALUES($1,$2) ON CONFLICT DO NOTHING`, project, manifest)
		if err != nil || tag.RowsAffected() == 1 {
			return "", err
		}
	}
	if board.OwnerImportDelivery(ctx) {
		return "", nil
	}
	if board.ExplicitImportDelivery(ctx) {
		tag, err := tx.Exec(ctx, `UPDATE import_review_attempts SET lead_retries=lead_retries+1,automatic_used=true
 WHERE project_id=$1 AND manifest=$2 AND lead_retries<$3`, project, manifest, leadReviewRetries)
		if err != nil || tag.RowsAffected() == 1 {
			return "", err
		}
		return ownerReviewRetry, nil
	}
	return reviewRetryInstruction(ctx, tx, project, manifest)
}

func reviewRetryInstruction(ctx context.Context, tx *store.Tx, project, manifest string) (string, error) {
	var used int
	if err := tx.QueryRow(ctx, "SELECT lead_retries FROM import_review_attempts WHERE project_id=$1 AND manifest=$2", project, manifest).Scan(&used); err != nil {
		return "", err
	}
	if used >= leadReviewRetries {
		return ownerReviewRetry, nil
	}
	return "Retry delivery explicitly to replace only the unanswered reviewers.", nil
}
