package board

import (
	"context"
	"fmt"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportReleaseAfterSubmission(t *testing.T) {
	bothStores(t, func(t *testing.T, f *fixture) {
		f.write("release dependent work", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE projects SET import_request_id='import',import_deliverables='["Capture screens","Record artwork"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead' WHERE id='builder-1';
 UPDATE agents SET role='reviewer' WHERE id='builder-2';`)
			if err != nil {
				return err
			}
			b := f.board
			if _, err = b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
				return err
			}
			if _, err = b.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{addition("Verify configured test suites")}}); err == nil {
				t.Fatal("test execution entered import")
			}
			if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
				return err
			}
			var first, second string
			if err = tx.QueryRow(ctx, "SELECT a.id,b.id FROM sprints a JOIN sprints b ON b.project_id=a.project_id WHERE a.number=1 AND b.number=2").Scan(&first, &second); err != nil {
				return err
			}
			if err = b.StartTeam(ctx, tx, lead, builder1, first, ""); err != nil {
				return err
			}
			if err = b.CheckTeamStart(ctx, tx, lead, second); err != nil {
				t.Fatal("Unrelated work blocked", err)
			}
			if _, err = tx.Exec(ctx, "UPDATE sprints SET depends_on=ARRAY[$1::text] WHERE id=$2", first, second); err != nil {
				return err
			}
			if err = b.CheckTeamStart(ctx, tx, lead, second); err == nil {
				t.Fatal("Ignored declared dependency")
			}
			advanceImport(t, b, ctx, tx, first, "decompose", "Single screen")
			advanceImport(t, b, ctx, tx, first, "execute", "One deterministic capture.")
			advanceImport(t, b, ctx, tx, first, "collect", "Verified the asset.")
			advanceImport(t, b, ctx, tx, first, "done", "Recorded the pages.")
			return b.CheckTeamStart(ctx, tx, lead, second)
		})
	})
}

func TestVerificationProgress(t *testing.T) {
	t.Parallel()
	gap := func(n int) string {
		return fmt.Sprintf("%sMissing browser observations for revision 8 (%d remaining). Open the next screen.", IncompleteReview, n)
	}
	malformed := IncompleteReview + "Invalid checklist."
	for _, v := range []struct {
		current string
		past    []string
		stalled bool
	}{
		{gap(83), []string{gap(85), gap(109)}, false},
		{gap(83), []string{gap(83), gap(85)}, true},
		{gap(83), []string{malformed, gap(85)}, false},
		{malformed, []string{IncompleteReview + "a", IncompleteReview + "b"}, true},
		{malformed, []string{verificationHold + "Try another runner.", malformed}, false},
	} {
		if got := verificationStalled(v.current, v.past); got != v.stalled {
			t.Errorf("stalled=%v for %q after %q", got, v.current, v.past)
		}
	}
}
