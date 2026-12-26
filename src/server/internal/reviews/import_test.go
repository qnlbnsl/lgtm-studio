package reviews

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestImportRoundHistory(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			for _, scenario := range []string{"minor", "major", "progress", "repeated", "guard", "clean", "amendment"} {
				t.Run(scenario, func(t *testing.T) {
					t.Parallel()
					checkImportRoundHistory(t, backend, scenario)
				})
			}
		})
	}
}

func checkImportRoundHistory(t *testing.T, backend, scenario string) {
	var f *fixture
	if backend == "postgres" {
		f = newFixture(t)
	} else {
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "rounds.db"))
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Migrate(t.Context()); err != nil {
			db.Close()
			t.Fatal(err)
		}
		f = fixtureWithDatabase(t, db, board.Migrations())
	}
	sprint := f.plan()
	var seriesID string
	closed := 0
	f.reviews.SetRoundClosed(func(context.Context, *store.Tx, string) error { closed++; return nil })
	if scenario == "guard" {
		f.reviews.SetRoundLimit(func(context.Context, *store.Tx, string, linkv1.ReviewSeriesKind) (uint32, bool, error) {
			return 1, true, nil
		})
	}
	rounds := 1
	if scenario == "major" || scenario == "amendment" || scenario == "progress" || scenario == "repeated" {
		rounds = 3
	}
	for n := 1; n <= rounds; n++ {
		f.write("record actual import reviewer", func(ctx context.Context, tx *store.Tx) error {
			if scenario == "amendment" && n == 3 {
				if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,105,'paused','Owner-approved revision',true)", sprint); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,$2,'collect','Review this',false)", sprint, 100+n*2); err != nil {
				return err
			}
			input := board.ImportRound{Project: "p1", Sprint: sprint, Worker: reviewers[n-1], Submission: 100 + n*2, Statement: 1, Summary: "Independent review", Pass: scenario == "clean" || scenario == "minor"}
			if scenario != "clean" {
				risk := uint32(150)
				if scenario == "minor" {
					risk = 149
				}
				input.Findings = []*linkv1.Finding{{Text: "Observed on the integrated preview.", RiskScore: proto.Uint32(risk)}}
			}
			if scenario == "progress" || scenario == "repeated" {
				check := 1
				if scenario == "progress" {
					check = n
				}
				input.Findings[0].Text = fmt.Sprintf("0123456789abcdef-%d Failed during round %d.", check, n)
			}
			reason, err := f.reviews.RecordImportRound(ctx, tx, input)
			if err != nil {
				return err
			}
			if (reason != "") != (scenario == "guard" || n == 3 && (scenario == "major" || scenario == "repeated")) {
				t.Fatalf("round %d pause: %q", n, reason)
			}
			if scenario == "guard" && !strings.Contains(reason, "repository") {
				t.Fatal(reason)
			}
			return tx.QueryRow(ctx, "SELECT id FROM review_series WHERE sprint_id=$1", sprint).Scan(&seriesID)
		})
	}
	if scenario == "clean" || scenario == "minor" {
		f.write("import review stays current", func(ctx context.Context, tx *store.Tx) error {
			ok, err := board.ProductReviewCurrent(ctx, tx, sprint)
			if !ok || err != nil {
				t.Fatal("stale pass", err)
			}
			return nil
		})
	}
	series := f.series(seriesID)
	if len(series.Rounds) != rounds || closed != rounds {
		t.Fatal("round history or usage missing", series, closed)
	}
	for _, round := range series.Rounds {
		if scenario == "amendment" && round.Number == 3 && (!round.ApprovedByOwner || round.GetScopeChange() == "") {
			t.Fatal("Missing approved change", round)
		}
		if round.ClosedAt == nil {
			t.Fatal("review left open")
		}
		if scenario == "clean" {
			if len(round.Scores) > 0 {
				t.Fatal("unexpected findings")
			}
			continue
		}
		if len(round.Scores) != 1 || len(round.Findings) != 1 || round.Scores[0].Statement != "E1" {
			t.Fatal(round)
		}
		want := uint32(3)
		if scenario == "minor" {
			want = 1
		}
		if round.Scores[0].Points != want || round.Scores[0].Stuck != (round.Number == 3 && (scenario == "major" || scenario == "repeated")) {
			t.Fatal(round)
		}
		f.write("check recorded reviewer", func(ctx context.Context, tx *store.Tx) error {
			var count int
			err := tx.QueryRow(ctx, "SELECT count(*) FROM tasks WHERE id=$1 AND series_id=$2 AND completed_by_agent_id=$3 AND state='done'", round.Findings[0].ReviewTaskId, seriesID, reviewers[round.Number-1]).Scan(&count)
			if count != 1 {
				t.Fatal("review task missing", err)
			}
			return err
		})
	}
}

func TestImportVerificationCommitsOnce(t *testing.T) {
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
		for _, step := range [][2]string{{"decompose", "Single asset"}, {"execute", "Solo: A single asset needs registration."}, {"collect", "Verified the asset."}, {"verify", "Recorded artwork."}} {
			if _, err = b.MoveSprint(ctx, tx, reviewers[0], &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: step[0], Output: step[1]}); err != nil {
				return fmt.Errorf("move %s: %w", step[0], err)
			}
		}
		check := acceptance.Checks("sprint/"+id, goal, "")[0].Id
		result := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Observed the correct artwork in the saved view."}],"findings":[{"id":"%s","risk_score":25,"text":"The optional control emitted a warning."}]}`, check, check)
		for n, answer := range []string{"no verdict", result} {
			r, err := board.PrepareImportReview(ctx, tx, lead, reviewers[0])
			if err != nil {
				return err
			}
			worker := reviewers[n+1]
			if err = r.Bind(ctx, tx, worker); err != nil {
				return err
			}
			if ok, err := b.ApplyImportReview(ctx, tx, worker, answer); err != nil || !ok {
				t.Fatal("apply", ok, err)
			}
			if ok, err := b.ApplyImportReview(ctx, tx, worker, answer); err != nil || ok {
				t.Fatal("replay", ok, err)
			}
		}
		var phase string
		var points, rounds int
		err = tx.QueryRow(ctx, `SELECT s.phase_id,count(*),sum(sc.points) FROM sprints s JOIN review_series rs ON rs.sprint_id=s.id JOIN review_scores sc ON sc.series_id=rs.id WHERE s.id=$1 GROUP BY s.phase_id`, id).Scan(&phase, &rounds, &points)
		if err != nil || phase != "done" || rounds != 1 || points != 1 {
			t.Fatal(phase, rounds, points, err)
		}
		return nil
	})
}
