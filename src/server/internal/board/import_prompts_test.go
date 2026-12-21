package board

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportChoicesInOpeningAndReview(t *testing.T) {
	f := newFixture(t)
	b := f.board
	f.write("apply import decisions", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE agents ADD COLUMN branch text, ADD COLUMN holds_folder boolean DEFAULT false, ADD COLUMN resume_mark text;
ALTER TABLE projects ADD COLUMN import_deliverables text;
ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
UPDATE projects SET goal='Begin Define. Start discovery workers.', import_start_commit='original',import_request_id='import',import_deliverables='["Recreate the approved page"]' WHERE id='p1';
DELETE FROM project_stages WHERE project_id='p1';
UPDATE agents SET role='team_lead' WHERE id='builder-1';
INSERT INTO import_discovery(project_id, part, state, single_product) VALUES('p1','products','reported',true);
INSERT INTO import_discovery(project_id, part, state, detail) VALUES('p1','interface','reported','Previews · Recreate the interface even with reusable controls');
INSERT INTO import_options(project_id) VALUES('p1');`)
		if err != nil {
			return err
		}
		first, err := b.EnterFirstPhase(ctx, tx, "p1")
		if err != nil {
			return err
		}
		checkPolicy := func(text string) {
			t.Helper()
			if !strings.Contains(text, "Only Configure and run requires one baseline") || strings.Contains(text, "Never run tests") || strings.Contains(text, "Tests are off.") {
				t.Fatalf("conflicting baseline policy %s", text)
			}
		}
		checkPolicy(first.Text)
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err == nil || !strings.Contains(err.Error(), "Extras") {
			t.Fatal("premature approval", err)
		}
		if _, err = tx.Exec(ctx, `UPDATE projects SET import_extras='{"path":"PATH_SKIP"}' WHERE id='p1'`); err != nil {
			return err
		}
		for _, tc := range []struct{ choice, run, want string }{
			{"discover", "", "Document commands without a run"},
			{"configure", "", "Save settings without a run"},
			{"baseline", "", "Start the one outstanding baseline"},
			{"baseline", "saved-run", "Reuse baseline run saved-run"},
		} {
			if _, err = tx.Exec(ctx, "UPDATE import_options SET testing=$1,run_id=$2 WHERE project_id='p1'", tc.choice, tc.run); err != nil {
				return err
			}
			current, err := b.OpeningSteps(ctx, tx, lead)
			if err != nil {
				return err
			}
			if !strings.Contains(current.Text, tc.want) || strings.Contains(current.Text, "Start the one outstanding baseline") != (tc.choice == "baseline" && tc.run == "") {
				t.Fatalf("incorrect policy for %v: %s", tc, current.Text)
			}
		}
		for _, deferred := range []bool{false, true} {
			if _, err = tx.Exec(ctx, "UPDATE import_options SET run_id='',failed_baseline_commit='original',baseline_deferred=$1 WHERE project_id='p1'", deferred); err != nil {
				return err
			}
			current, err := b.OpeningSteps(ctx, tx, lead)
			if err != nil {
				return err
			}
			if strings.Contains(current.Text, "Start the one outstanding baseline") || strings.Contains(current.Text, "The baseline was deferred") != deferred || strings.Contains(current.Text, "Baseline preparation failed") == deferred {
				t.Fatalf("incorrect preparation recovery for deferred=%t: %s", deferred, current.Text)
			}
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
			return err
		}
		current, err := b.OpeningSteps(ctx, tx, lead)
		if err != nil {
			return err
		}
		checkPolicy(current.Text)
		if !strings.Contains(current.Text, "single product recorded, no Products question") {
			t.Fatal("the resumed lead lost the Products decision")
		}
		var sprint string
		if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1'").Scan(&sprint); err != nil {
			return err
		}
		checkPreview := func(text string) {
			t.Helper()
			if !strings.Contains(text, "Recreate the interface even with reusable controls") || !strings.Contains(text, "custom recreation") || strings.Contains(text, "stand-ins for available real components") || strings.Contains(text, "reuse real product components first") {
				t.Fatal(text)
			}
		}
		team, err := TeamBrief(ctx, tx, sprint, "")
		if err != nil {
			return err
		}
		checkPreview(team)
		if !strings.Contains(team, "read_design_record kind preview with clicks") || !strings.Contains(team, "Check the commit matches") {
			t.Fatal("missing browser fallback for teams without local Chromium")
		}
		if err = b.StartTeam(ctx, tx, lead, builder1, sprint, ""); err != nil {
			return err
		}
		advanceImport(t, b, ctx, tx, sprint, "decompose", "One interactive preview with local fixtures.")
		task := build("Recreate page", []string{"page.html"})
		task.DoneWhen = "The page opens with a working button."
		added, err := b.AddTasks(ctx, tx, builder1, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{task}})
		if err != nil {
			return err
		}
		brief, err := Brief(ctx, tx, added.Tasks[0].TaskId)
		if err != nil {
			return err
		}
		checkPreview(brief)
		if _, err = tx.Exec(ctx, "UPDATE sprints SET phase_id='verify' WHERE id=$1", sprint); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO sprint_outputs(sprint_id, number,phase_id,text,by_owner) VALUES ($1,2,'collect','Integrated preview', false)`, sprint); err != nil {
			return err
		}
		review, err := PrepareImportReview(ctx, tx, lead, builder1)
		if err != nil {
			return err
		}
		checkPreview(review.Brief)
		for role, text := range map[string]string{"team lead": team, "reviewer": review.Brief} {
			for _, term := range []string{"preview_id", "route", "read_design_record", "style_properties", "browser.computedStyles", "Never use browser_tab"} {
				if !strings.Contains(text, term) {
					t.Errorf("%s brief lacks %q", role, term)
				}
			}
		}
		return nil
	})
}
