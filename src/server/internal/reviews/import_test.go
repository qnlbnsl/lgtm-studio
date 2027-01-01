package reviews

import (
	"context"
	"fmt"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportSubmissionDoesNotScoreATeamReview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("verify an import through the board", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE import_discovery (project_id text,part text,state text,worker_id text,detail text,single_product boolean DEFAULT false,waived boolean DEFAULT false);
CREATE TABLE import_options (project_id text,testing text,setup_policy text,run_id text,failed_baseline_commit text,baseline_deferred boolean,refresh_base text DEFAULT '');
ALTER TABLE projects ADD COLUMN import_start_commit text;
ALTER TABLE projects ADD COLUMN import_checked_commit text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN import_scope_ready boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD COLUMN import_extras text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN import_extras_inventory text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN import_deliverables text;
ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
ALTER TABLE projects ADD COLUMN import_status integer NOT NULL DEFAULT 1;
ALTER TABLE projects ADD COLUMN import_end_requested boolean NOT NULL DEFAULT false;
UPDATE projects SET import_request_id='import',import_deliverables='["Record artwork"]' WHERE id='p1';
DELETE FROM end_result_statements WHERE project_id='p1';
DELETE FROM project_stages WHERE project_id='p1';
UPDATE agents SET role='team_lead' WHERE id='reviewer-1';`)
		if err != nil {
			return err
		}
		b := f.work
		if _, err = b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
			return err
		}
		var id, goal string
		if err = tx.QueryRow(ctx, "SELECT id,goal FROM sprints WHERE project_id='p1'").Scan(&id, &goal); err != nil {
			return err
		}
		if err = b.StartTeam(ctx, tx, lead, reviewers[0], id, "Artwork"); err != nil {
			return err
		}
		for _, step := range [][2]string{{"decompose", "Single asset"}, {"execute", "Solo: A single asset needs registration."}, {"collect", "Verified the asset."}, {"done", "Recorded artwork."}} {
			if _, err = b.MoveSprint(ctx, tx, reviewers[0], &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: step[0], Output: step[1]}); err != nil {
				return fmt.Errorf("move %s: %w", step[0], err)
			}
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM review_series WHERE sprint_id=$1", id).Scan(&count); err != nil || count != 0 {
			t.Fatal("team submission scored an individual review", count, err)
		}
		var accepted bool
		if err := tx.QueryRow(ctx, "SELECT accepted_sha256 IS NOT NULL FROM sprints WHERE id=$1 AND phase_id='done'", id).Scan(&accepted); err != nil || accepted {
			t.Fatal("team submission counted as independent approval", err)
		}
		return nil
	})
}
