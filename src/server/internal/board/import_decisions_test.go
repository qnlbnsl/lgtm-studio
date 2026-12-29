package board

import (
	"context"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportReviewBoundAndAmendment(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"different", "repeat", "malformed", "retry"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.write("review limits", func(ctx context.Context, tx *store.Tx) error {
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
				if _, err = tx.Exec(ctx, "UPDATE sprints SET depends_on='{}' WHERE id=$1", second); err != nil {
					return err
				}
				split := func() {
					advanceImport(t, b, ctx, tx, first, "decompose", "Single screen")
					advanceImport(t, b, ctx, tx, first, "execute", "Solo: A single asset needs registration.")
				}
				split()
				submit := func() error {
					if _, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: "collect", Output: "Verified the asset."}); err != nil {
						return err
					}
					_, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: "verify", Output: "Recorded the pages."})
					return err
				}
				rounds := 3
				if scenario != "different" && scenario != "retry" {
					rounds = 2
				}
				for i := range rounds {
					if i == 0 || scenario != "malformed" {
						if err = submit(); err != nil {
							return err
						}
					}
					r, err := PrepareImportReview(ctx, tx, lead, builder1)
					if err != nil {
						return err
					}
					if r.Label != "1. Capture screens" || !strings.Contains(r.Brief, r.Label) {
						t.Fatal(r.Label)
					}
					if scenario == "malformed" && i == 1 && r.Previous != builder2 {
						t.Fatal("lost the reviewer on an incomplete submission")
					}
					if scenario == "malformed" && r.Submission != 4 {
						t.Fatal("Retry replaced team evidence")
					}
					if err = r.Bind(ctx, tx, builder2); err != nil {
						return err
					}
					finding := fmt.Sprintf(`{"pass":false,"checks":[],"findings":["Missing page %d"]}`, i)
					if scenario == "repeat" {
						finding = `{"pass":false,"checks":[],"findings":["Missing page"]}`
					}
					if scenario == "malformed" {
						finding = "missing verdict"
					}
					before := len(f.told)
					if ok, err := b.ApplyImportReview(ctx, tx, builder2, finding); !ok || err != nil {
						t.Fatal(ok, err)
					}
					target := builder1
					if i == rounds-1 || scenario == "malformed" {
						target = lead
					}
					if len(f.told) != before+1 || !strings.HasPrefix(f.told[before], target+": ") {
						t.Fatal("wrong review recipient", i, f.told[before:])
					}
				}
				if scenario == "malformed" {
					var stage string
					if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", first).Scan(&stage); err != nil || stage != "verify" {
						t.Fatal("bad reviewer output consumed a repair", stage, err)
					}
					last := f.told[len(f.told)-1]
					if !strings.Contains(last, "Verification stalled") || strings.Contains(last, "allow one more") {
						t.Fatal("missing verification recovery", last)
					}
					return nil
				}
				if err = submit(); err == nil || !strings.Contains(err.Error(), importPaused) {
					t.Fatalf("resubmission not blocked: %v", err)
				}
				if !strings.Contains(f.told[len(f.told)-1], "allow one more fix") {
					t.Fatal("Lead missed blocker", f.told)
				}
				if err = b.CheckTeamStart(ctx, tx, lead, second); err != nil {
					t.Fatal("Paused review blocked another team", err)
				}
				if scenario == "retry" {
					if _, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: "execute"}); err == nil {
						t.Fatal("agent authorized its own retry")
					}
					before := len(f.told)
					if _, err := b.ownerMoveSprint(ctx, tx, first, "execute", false); err != nil {
						return err
					}
					if _, err := b.ownerMoveSprint(ctx, tx, first, "execute", false); err == nil {
						t.Fatal("replayed decision")
					}
					if len(f.told) != before+1 || !strings.HasPrefix(f.told[before], builder1+": ") {
						t.Fatal("expected one owner-authorized retry on the active team", f.told[before:])
					}
					if err = submit(); err != nil {
						return err
					}
					r, err := PrepareImportReview(ctx, tx, lead, builder1)
					if err != nil {
						return err
					}
					if err = r.Bind(ctx, tx, builder2); err != nil {
						return err
					}
					if ok, err := b.ApplyImportReview(ctx, tx, builder2, `{"pass":false,"findings":["another gap"]}`); !ok || err != nil {
						t.Fatal(ok, err)
					}
					var stage string
					if err = tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", first).Scan(&stage); err != nil || stage != "paused" {
						t.Fatal("retry did not stop", stage, err)
					}
					return nil
				}
				draft, err := b.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{addition("Amend statement 1: Record only the existing pages.")}})
				if err != nil {
					return err
				}
				if err = submit(); err == nil {
					t.Fatal("Pending proposal released the review")
				}
				if d := draft.Deliverables[2]; d.Statement != 3 || d.Number != 1 || d.Title != "Capture screens" {
					t.Fatal(d)
				}
				if err = b.agreeEndResult(ctx, tx, &webv1.AgreeEndResultRequest{ProjectId: "p1", Revision: draft.Revision, AcceptNumbers: []uint32{3}}); err != nil {
					return err
				}
				split()
				if err = submit(); err != nil {
					return err
				}
				r, err := PrepareImportReview(ctx, tx, lead, builder1)
				if err != nil {
					return err
				}
				if !strings.Contains(r.Brief, "statement 3 replaces statement 1") || !strings.Contains(r.Brief, "Record only the existing pages.") {
					t.Fatal("Owner decision missing from review")
				}
				var count int
				if err = tx.QueryRow(ctx, "SELECT count(*) FROM sprints WHERE project_id='p1'").Scan(&count); err != nil {
					return err
				}
				if count != 2 {
					t.Fatal("Amendment became separate work")
				}
				return nil
			})
		})
	}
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
