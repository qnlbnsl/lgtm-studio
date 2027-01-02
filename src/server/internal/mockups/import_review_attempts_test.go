package mockups

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// A new input key or a return to previous files enters through the initial
// dispatch path. Neither makes the same frozen manifest a new paid review.
func TestReviewAttemptBudgetLivesWithManifest(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit)
 VALUES('p','repo','folder','runner','lead','Import','Goal','import','lead','main','request','source')`); err != nil {
			return err
		}
		for _, manifest := range []string{"first", "second"} {
			if wait, err := reserveReviewBatch(ctx, tx, "p", manifest, true); err != nil || wait != "" {
				t.Fatalf("first review of %s was held: %q, %v", manifest, wait, err)
			}
			if _, err := tx.Exec(ctx, "UPDATE import_review_attempts SET automatic_used=true,lead_retries=2 WHERE project_id='p' AND manifest=$1", manifest); err != nil {
				return err
			}
		}
		if wait, err := reserveReviewBatch(ctx, tx, "p", "first", true); err != nil || wait != ownerReviewRetry {
			t.Fatalf("the old candidate got a new budget: %q, %v", wait, err)
		}
		var used bool
		if err := tx.QueryRow(ctx, "SELECT automatic_used FROM import_review_attempts WHERE project_id='p' AND manifest='first'").Scan(&used); err != nil {
			return err
		}
		if !used {
			t.Fatal("automatic retry became available again")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
